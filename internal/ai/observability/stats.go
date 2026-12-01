package observability

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strings"
	"time"
)

// Summary is the KPI block.
type Summary struct {
	Sessions           int     `json:"sessions"`
	Turns              int     `json:"turns"`
	PromptTokens       int64   `json:"prompt_tokens"`
	CompletionTokens   int64   `json:"completion_tokens"`
	TotalTokens        int64   `json:"total_tokens"`
	EstimatedCostUSD   float64 `json:"estimated_cost_usd"`
	PricedTurns        int     `json:"priced_turns"`
	UnpricedTurns      int     `json:"unpriced_turns"`
	SuccessRate        float64 `json:"success_rate"`
	TimeoutRate        float64 `json:"timeout_rate"`
	DeniedTurns        int     `json:"denied_turns"`
	AvgTTFBMS          float64 `json:"avg_ttfb_ms"`
	AvgDurationMS      float64 `json:"avg_duration_ms"`
	ApprovalRejectRate float64 `json:"approval_reject_rate"`
	Rollbacks          int     `json:"rollbacks"`
}

// ToolRow is one line of the tool distribution table.
type ToolRow struct {
	Tool    string  `json:"tool"`
	Module  string  `json:"module"`
	Calls   int     `json:"calls"`
	OK      int     `json:"ok"`
	Failed  int     `json:"failed"`
	AvgMS   float64 `json:"avg_ms"`
	Success float64 `json:"success_rate"`
}

// ApprovalStats is derived from the approvals table, not from the model's
// self-report, so a rejected write is counted even if the turn ended early.
type ApprovalStats struct {
	Total    int `json:"total"`
	Approved int `json:"approved"`
	Rejected int `json:"rejected"`
	Used     int `json:"used"`
	Expired  int `json:"expired"`
	Pending  int `json:"pending"`
}

// Report is the /stats payload. Coverage is attached by the HTTP layer because
// only the registry knows how many tools each module exposes.
type Report struct {
	Range     string        `json:"range"`
	From      int64         `json:"from"`
	To        int64         `json:"to"`
	Summary   Summary       `json:"summary"`
	Tools     []ToolRow     `json:"tools"`
	Approvals ApprovalStats `json:"approvals"`
	Coverage  []Coverage    `json:"coverage,omitempty"`
}

// Coverage is per-module tool visibility vs actual use.
type Coverage struct {
	Module string  `json:"module"`
	Tools  int     `json:"tools"`
	Used   int     `json:"used"`
	Rate   float64 `json:"rate"`
}

// Stats aggregates the requested range. Invalid ranges are rejected rather
// than silently widened: the UI shows a stable 24h/7d/30d selector.
func (s *Store) Stats(ctx context.Context, rawRange string) (Report, error) {
	label, window, ok := ParseRange(rawRange)
	if !ok {
		return Report{}, fmt.Errorf("range must be 24h, 7d or 30d")
	}
	to := s.now().UTC()
	from := to.Add(-window)
	out := Report{Range: label, From: from.UnixMilli(), To: to.UnixMilli()}
	if err := s.summary(ctx, from.UnixMilli(), &out); err != nil {
		return Report{}, err
	}
	tools, err := s.tools(ctx, from.UnixMilli())
	if err != nil {
		return Report{}, err
	}
	out.Tools = tools
	out.Approvals = s.approvals(ctx, from.UnixMilli())
	out.Summary.Rollbacks = s.rollbacks(ctx, from)
	if total := out.Approvals.Total; total > 0 {
		out.Summary.ApprovalRejectRate = percent(out.Approvals.Rejected, total)
	}
	return out, nil
}

// ParseRange turns the wire value into a window. Empty means 24h.
func ParseRange(raw string) (string, time.Duration, bool) {
	switch strings.TrimSpace(raw) {
	case "", "24h":
		return "24h", 24 * time.Hour, true
	case "7d":
		return "7d", 7 * 24 * time.Hour, true
	case "30d":
		return "30d", 30 * 24 * time.Hour, true
	default:
		return "", 0, false
	}
}

func (s *Store) summary(ctx context.Context, since int64, out *Report) error {
	var sessions, turns, priced, denied sql.NullInt64
	var prompt, completion, total, cost sql.NullInt64
	var ok, timeout, ttfb, duration sql.NullFloat64
	err := s.db.QueryRowContext(ctx, `SELECT
		COUNT(DISTINCT NULLIF(conv_id,'')), COUNT(*),
		COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0),
		COALESCE(SUM(total_tokens),0), COALESCE(SUM(cost_micros),0),
		COALESCE(SUM(priced),0),
		COALESCE(SUM(CASE WHEN status='ok' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN status='timeout' OR error_code LIKE '%timeout%' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN decision='denied' THEN 1 ELSE 0 END),0),
		AVG(CASE WHEN ttfb_ms>0 THEN ttfb_ms END),
		AVG(CASE WHEN duration_ms>0 THEN duration_ms END)
		FROM sp_ai_turns WHERE started_at >= ?`, since).
		Scan(&sessions, &turns, &prompt, &completion, &total, &cost, &priced,
			&ok, &timeout, &denied, &ttfb, &duration)
	if err != nil {
		return err
	}
	out.Summary = Summary{
		Sessions: int(sessions.Int64), Turns: int(turns.Int64),
		PromptTokens: prompt.Int64, CompletionTokens: completion.Int64,
		TotalTokens: total.Int64, EstimatedCostUSD: float64(cost.Int64) / 1e6,
		PricedTurns: int(priced.Int64), DeniedTurns: int(denied.Int64),
		AvgTTFBMS: round(ttfb.Float64), AvgDurationMS: round(duration.Float64),
	}
	out.Summary.UnpricedTurns = out.Summary.Turns - out.Summary.PricedTurns
	out.Summary.SuccessRate = percent(int(ok.Float64), out.Summary.Turns)
	out.Summary.TimeoutRate = percent(int(timeout.Float64), out.Summary.Turns)
	return nil
}

func (s *Store) tools(ctx context.Context, since int64) ([]ToolRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT tool,module,COUNT(*),
		COALESCE(SUM(ok),0), COALESCE(AVG(duration_ms),0)
		FROM sp_ai_tool_calls WHERE created_at >= ?
		GROUP BY tool,module ORDER BY COUNT(*) DESC, tool ASC LIMIT 100`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ToolRow, 0, 16)
	for rows.Next() {
		var r ToolRow
		var ok int
		var avg sql.NullFloat64
		if err := rows.Scan(&r.Tool, &r.Module, &r.Calls, &ok, &avg); err != nil {
			return nil, err
		}
		r.OK, r.Failed = ok, r.Calls-ok
		r.AvgMS = round(avg.Float64)
		r.Success = percent(ok, r.Calls)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) approvals(ctx context.Context, since int64) ApprovalStats {
	var out ApprovalStats
	rows, err := s.db.QueryContext(ctx,
		`SELECT status,COUNT(*) FROM approvals WHERE created_at >= ? GROUP BY status`, since)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var n int
		if rows.Scan(&status, &n) != nil {
			continue
		}
		out.Total += n
		switch status {
		case "approved":
			out.Approved = n
		case "rejected":
			out.Rejected = n
		case "used":
			out.Used = n
		case "expired":
			out.Expired = n
		case "pending":
			out.Pending = n
		}
	}
	return out
}

func (s *Store) rollbacks(ctx context.Context, from time.Time) int {
	var n int
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_logs
		WHERE ts >= ? AND (event LIKE '%rollback%' OR detail_json LIKE '%rollback%')`,
		from.UTC().Format("2006-01-02T15:04:05.000000000Z07:00")).Scan(&n)
	return n
}

func percent(part, total int) float64 {
	if total <= 0 {
		return 0
	}
	return round(float64(part) / float64(total) * 100)
}

func round(v float64) float64 {
	return math.Round(v*10) / 10
}
