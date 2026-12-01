// Package observability records AI turn and tool-call facts.
//
// The transcript shows what the operator saw; this package answers what the
// assistant cost, which tools it used, how often it failed and how often a
// human refused. Writes go through the panel's single-writer queue.
package observability

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"saopanel/internal/store/writer"
)

// Turn is one terminal chat turn.
type Turn struct {
	ID           string
	ConvID       string
	Model        string
	ProviderID   string
	StartedAt    int64
	EndedAt      int64
	TTFBMS       int64
	DurationMS   int64
	InputTokens  int
	OutputTokens int
	TotalTokens  int
	CostMicros   int64
	Priced       bool
	ToolCalls    int
	Status       string
	ErrorCode    string
	Decision     string
}

// ToolCall is one tool invocation observed in the stream.
type ToolCall struct {
	TurnID     string
	ConvID     string
	Tool       string
	Module     string
	Risk       string
	OK         bool
	DurationMS int64
	CreatedAt  int64
}

// Execer is the single-writer surface.
type Execer interface {
	Exec(ctx context.Context, query string, args ...any) error
}

type groupWriter interface {
	ExecGroup(ctx context.Context, stmts []writer.Stmt) error
}

// Store owns the two AI observability tables.
type Store struct {
	db  *sql.DB
	w   Execer
	now func() time.Time
}

// New requires a database. A nil writer is allowed for read-only tests.
func New(db *sql.DB, w Execer, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, w: w, now: now}
}

// Record persists one turn and its tool calls. It is a no-op when the writer
// is absent so a read-only deployment can still render an empty dashboard.
func (s *Store) Record(ctx context.Context, turn Turn, calls []ToolCall) error {
	if s.w == nil {
		return errors.New("ai observability: write store unavailable")
	}
	if turn.ID == "" {
		return errors.New("ai observability: turn id is required")
	}
	if turn.EndedAt == 0 {
		turn.EndedAt = s.now().UTC().UnixMilli()
	}
	if turn.Status == "" {
		turn.Status = "ok"
	}
	stmts := make([]writer.Stmt, 0, len(calls)+1)
	stmts = append(stmts, writer.Stmt{
		Query: `INSERT INTO sp_ai_turns
			(id,conv_id,model,provider_id,started_at,ended_at,ttfb_ms,duration_ms,
			 input_tokens,output_tokens,total_tokens,cost_micros,priced,tool_calls,
			 status,error_code,decision)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		Args: []any{
			turn.ID, turn.ConvID, turn.Model, turn.ProviderID, turn.StartedAt,
			turn.EndedAt, turn.TTFBMS, turn.DurationMS, turn.InputTokens,
			turn.OutputTokens, turn.TotalTokens, turn.CostMicros, boolInt(turn.Priced),
			turn.ToolCalls, turn.Status, turn.ErrorCode, turn.Decision,
		},
	})
	for _, c := range calls {
		if c.CreatedAt == 0 {
			c.CreatedAt = turn.StartedAt
		}
		stmts = append(stmts, writer.Stmt{
			Query: `INSERT INTO sp_ai_tool_calls
				(turn_id,conv_id,tool,module,risk,ok,duration_ms,created_at)
				VALUES (?,?,?,?,?,?,?,?)`,
			Args: []any{c.TurnID, c.ConvID, c.Tool, c.Module, c.Risk,
				boolInt(c.OK), c.DurationMS, c.CreatedAt},
		})
	}
	if gw, ok := s.w.(groupWriter); ok {
		return gw.ExecGroup(ctx, stmts)
	}
	for _, stmt := range stmts {
		if err := s.w.Exec(ctx, stmt.Query, stmt.Args...); err != nil {
			return err
		}
	}
	return nil
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
