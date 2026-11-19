// Package approval implements the human gate in front of write tools (01 §7.2).
//
// A write call carries a nonce, never a boolean. The nonce is created by
// POST /api/approvals, approved by a human (or an operator token), and is
// single-use: Consume flips approved→used atomically and only succeeds once.
// The approval is bound to the tool name and a hash of the arguments, so an
// approval for one payload cannot be replayed for another.
//
// Expiry is five minutes from creation. A pending row that outlives it is
// marked expired by Sweep and by Consume itself — a clock is not a queue.
package approval

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"saopanel/internal/core/audit"
	"saopanel/internal/store/writer"
)

// Status is the lifecycle of one approval.
type Status string

const (
	Pending  Status = "pending"
	Approved Status = "approved"
	Rejected Status = "rejected"
	Used     Status = "used"
	Expired  Status = "expired"
)

// DefaultTTL is the five-minute window from 05 §M1-B.
const DefaultTTL = 5 * time.Minute

// Error codes are the stable strings the invoke envelope and tests branch on.
const (
	CodeRequired = "approval_required"
	CodeExpired  = "approval_expired"
)

// Error is a coded approval failure. Code is a method, not a field, because
// the invoke dispatcher sniffs for `interface{ Code() string }`.
type Error struct {
	ErrCode string
	Msg     string
}

func (e *Error) Error() string { return e.Msg }

// Code implements the invoke error interface.
func (e *Error) Code() string { return e.ErrCode }

// Approval is one row.
type Approval struct {
	ID        string `json:"id"`
	Nonce     string `json:"nonce"`
	Tool      string `json:"tool"`
	ArgsHash  string `json:"args_hash"`
	Risk      string `json:"risk"`
	Actor     string `json:"actor"`
	Reason    string `json:"reason,omitempty"`
	Status    Status `json:"status"`
	CreatedAt int64  `json:"created_at"`
	ExpiresAt int64  `json:"expires_at"`
	DecidedAt int64  `json:"decided_at,omitempty"`
	DecidedBy string `json:"decided_by,omitempty"`
	UsedAt    int64  `json:"used_at,omitempty"`
}

// Request is what a caller asks to be approved.
type Request struct {
	Tool     string
	ArgsHash string
	Risk     string
	Actor    string
	Reason   string
}

// Service owns the approvals table.
type Service struct {
	db  *sql.DB
	w   *writer.Writer
	log *slog.Logger
	now func() time.Time
	ttl time.Duration
}

// Options wires a Service.
type Options struct {
	DB     *sql.DB
	Writer *writer.Writer
	Logger *slog.Logger
	Now    func() time.Time
	TTL    time.Duration
}

// New builds the service.
func New(o Options) (*Service, error) {
	if o.DB == nil || o.Writer == nil {
		return nil, errors.New("approval: DB and Writer are required")
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.TTL <= 0 {
		o.TTL = DefaultTTL
	}
	return &Service{db: o.DB, w: o.Writer, log: o.Logger, now: o.Now, ttl: o.TTL}, nil
}

// Create records a pending request and returns its nonce. The caller shows the
// nonce to the human; it is the only secret in the flow.
func (s *Service) Create(ctx context.Context, req Request) (Approval, error) {
	if strings.TrimSpace(req.Tool) == "" {
		return Approval{}, errors.New("approval: tool is required")
	}
	if req.Risk == "" {
		req.Risk = "write"
	}
	id, err := randomID("a", 12)
	if err != nil {
		return Approval{}, err
	}
	nonce, err := randomID("", 16)
	if err != nil {
		return Approval{}, err
	}
	now := s.now().UTC()
	a := Approval{
		ID: id, Nonce: nonce, Tool: req.Tool, ArgsHash: req.ArgsHash,
		Risk: req.Risk, Actor: req.Actor, Reason: req.Reason,
		Status: Pending, CreatedAt: now.UnixMilli(),
		ExpiresAt: now.Add(s.ttl).UnixMilli(),
	}
	err = s.w.Exec(ctx, `INSERT INTO approvals
		(id, nonce, tool, args_hash, risk, actor, reason, status, created_at, expires_at)
		VALUES (?,?,?,?,?,?,?,?,?,?)`,
		a.ID, a.Nonce, a.Tool, a.ArgsHash, a.Risk, a.Actor, a.Reason, string(a.Status),
		a.CreatedAt, a.ExpiresAt)
	if err != nil {
		return Approval{}, err
	}
	audit.Emit(ctx, audit.Event{
		Event: "approval.created", ApprovalID: a.ID, Tool: a.Tool, Actor: a.Actor,
	})
	return a, nil
}

// Approve marks a pending request approved. It is idempotent for the same id
// only while still pending; approving twice is a conflict, not a no-op.
func (s *Service) Approve(ctx context.Context, id, by string) (Approval, error) {
	return s.decide(ctx, id, Approved, by, "")
}

// Reject closes a pending request as rejected. The nonce stays dead forever.
func (s *Service) Reject(ctx context.Context, id, by, reason string) (Approval, error) {
	return s.decide(ctx, id, Rejected, by, reason)
}

func (s *Service) decide(ctx context.Context, id string, to Status, by, reason string) (Approval, error) {
	a, err := s.Get(ctx, id)
	if err != nil {
		return Approval{}, err
	}
	if a.Status != Pending {
		return Approval{}, &Error{ErrCode: CodeRequired, Msg: "approval " + id + " is " + string(a.Status)}
	}
	if s.now().UnixMilli() >= a.ExpiresAt {
		_ = s.expire(ctx, id)
		return Approval{}, &Error{ErrCode: CodeExpired, Msg: "approval " + id + " expired"}
	}
	now := s.now().UnixMilli()
	_, err = s.w.ExecResult(ctx, `UPDATE approvals SET status=?, decided_at=?, decided_by=?, reason=?
		WHERE id=? AND status='pending'`, string(to), now, by, reason, id)
	if err != nil {
		return Approval{}, err
	}
	a.Status, a.DecidedAt, a.DecidedBy = to, now, by
	if reason != "" {
		a.Reason = reason
	}
	audit.Emit(ctx, audit.Event{
		Event: "approval.decided", ApprovalID: id, Actor: by,
		Extra: map[string]any{"status": string(to)},
	})
	return a, nil
}

// Consume validates a nonce for this exact call and burns it. Every failure
// mode returns a coded error so the caller can render the right message.
func (s *Service) Consume(ctx context.Context, nonce, tool, argsHash string) (Approval, error) {
	if strings.TrimSpace(nonce) == "" {
		return Approval{}, &Error{ErrCode: CodeRequired, Msg: "write tools need an approval nonce"}
	}
	a, err := s.byNonce(ctx, nonce)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Approval{}, &Error{ErrCode: CodeRequired, Msg: "unknown approval nonce"}
		}
		return Approval{}, err
	}
	switch a.Status {
	case Used:
		return Approval{}, &Error{ErrCode: CodeRequired, Msg: "approval nonce was already used"}
	case Rejected:
		return Approval{}, &Error{ErrCode: CodeRequired, Msg: "approval was rejected"}
	case Expired:
		return Approval{}, &Error{ErrCode: CodeExpired, Msg: "approval expired"}
	}
	if s.now().UnixMilli() >= a.ExpiresAt {
		_ = s.expire(ctx, a.ID)
		return Approval{}, &Error{ErrCode: CodeExpired, Msg: "approval expired"}
	}
	if a.Status != Approved {
		return Approval{}, &Error{ErrCode: CodeRequired, Msg: "approval is still pending"}
	}
	if a.Tool != tool || (a.ArgsHash != "" && a.ArgsHash != argsHash) {
		return Approval{}, &Error{ErrCode: CodeRequired, Msg: "approval does not match this call"}
	}
	now := s.now().UnixMilli()
	rows, err := s.w.ExecResult(ctx, `UPDATE approvals SET status='used', used_at=?
		WHERE id=? AND status='approved'`, now, a.ID)
	if err != nil {
		return Approval{}, err
	}
	if rows == 0 {
		return Approval{}, &Error{ErrCode: CodeRequired, Msg: "approval nonce was already used"}
	}
	a.Status, a.UsedAt = Used, now
	audit.Emit(ctx, audit.Event{Event: "approval.consumed", ApprovalID: a.ID, Tool: a.Tool})
	return a, nil
}

// Get returns one approval by id.
func (s *Service) Get(ctx context.Context, id string) (Approval, error) {
	return s.scan(s.db.QueryRowContext(ctx, selectCols+` WHERE id=?`, id))
}

func (s *Service) byNonce(ctx context.Context, nonce string) (Approval, error) {
	return s.scan(s.db.QueryRowContext(ctx, selectCols+` WHERE nonce=?`, nonce))
}

// List returns the newest approvals first.
func (s *Service) List(ctx context.Context, limit int) ([]Approval, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, selectCols+` ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Approval
	for rows.Next() {
		a, err := s.scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Sweep expires pending rows whose window has passed. It returns the count.
func (s *Service) Sweep(ctx context.Context) (int, error) {
	now := s.now().UnixMilli()
	rows, err := s.w.ExecResult(ctx,
		`UPDATE approvals SET status='expired' WHERE status='pending' AND expires_at<=?`, now)
	return int(rows), err
}

func (s *Service) expire(ctx context.Context, id string) error {
	return s.w.Exec(ctx, `UPDATE approvals SET status='expired' WHERE id=? AND status='pending'`, id)
}

const selectCols = `SELECT id, nonce, tool, args_hash, risk, actor, reason, status,
	created_at, expires_at, COALESCE(decided_at,0), decided_by, COALESCE(used_at,0) FROM approvals`

type scanner interface{ Scan(...any) error }

func (s *Service) scan(row scanner) (Approval, error) {
	var a Approval
	var status string
	err := row.Scan(&a.ID, &a.Nonce, &a.Tool, &a.ArgsHash, &a.Risk, &a.Actor, &a.Reason,
		&status, &a.CreatedAt, &a.ExpiresAt, &a.DecidedAt, &a.DecidedBy, &a.UsedAt)
	if err != nil {
		return Approval{}, err
	}
	a.Status = Status(status)
	return a, nil
}

func randomID(prefix string, n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("approval: random: %w", err)
	}
	return prefix + hex.EncodeToString(b), nil
}
