package observability

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/store"
	"saopanel/internal/store/writer"
)

func testStore(t *testing.T, now time.Time) (*Store, *writer.Writer, context.Context) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "obs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	w, err := writer.Open(db.SQL(), writer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	w.Start(ctx)
	t.Cleanup(w.Close)
	return New(db.SQL(), w, func() time.Time { return now }), w, ctx
}

func TestStatsAggregatesTurnsToolsAndApprovals(t *testing.T) {
	now := time.Unix(1_700_100_000, 0)
	s, w, ctx := testStore(t, now)
	start := now.Add(-time.Hour).UnixMilli()
	err := s.Record(ctx, Turn{
		ID: "t1", ConvID: "c1", Model: "gpt-4o-mini", ProviderID: "p1",
		StartedAt: start, EndedAt: start + 2000, TTFBMS: 300, DurationMS: 2000,
		InputTokens: 1000, OutputTokens: 100, TotalTokens: 1100,
		CostMicros: 210, Priced: true, ToolCalls: 2, Status: "ok",
	}, []ToolCall{
		{TurnID: "t1", Tool: "logs.query", Module: "logs", Risk: "read", OK: true, DurationMS: 20},
		{TurnID: "t1", Tool: "file.write", Module: "file", Risk: "write", OK: false, DurationMS: 30},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Record(ctx, Turn{
		ID: "t2", ConvID: "c1", Model: "gpt-4o-mini", StartedAt: start,
		EndedAt: start + 1000, Status: "timeout", ErrorCode: "turn_timeout",
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := w.Exec(ctx, `INSERT INTO approvals
		(id,nonce,tool,args_hash,risk,actor,reason,status,created_at,expires_at)
		VALUES ('a1','n1','file.write','h','write','ai','','rejected',?,?)`,
		start, start+300000); err != nil {
		t.Fatal(err)
	}
	if err := w.Exec(ctx, `INSERT INTO audit_logs
		(ts,actor,event,target,detail_json,prev_hash,hash)
		VALUES (?,?,?,?,?,?,?)`,
		now.UTC().Format(time.RFC3339Nano), "ai", "safety.rollback", "file", `{}`, "", "h"); err != nil {
		t.Fatal(err)
	}

	report, err := s.Stats(ctx, "24h")
	if err != nil {
		t.Fatal(err)
	}
	if report.Summary.Turns != 2 || report.Summary.Sessions != 1 ||
		report.Summary.TotalTokens != 1100 || report.Summary.EstimatedCostUSD <= 0 {
		t.Fatalf("summary = %+v", report.Summary)
	}
	if report.Summary.SuccessRate != 50 || report.Summary.TimeoutRate != 50 {
		t.Fatalf("rates = %+v", report.Summary)
	}
	if len(report.Tools) != 2 || report.Tools[0].Calls != 1 {
		t.Fatalf("tools = %+v", report.Tools)
	}
	if report.Approvals.Rejected != 1 || report.Summary.ApprovalRejectRate != 100 {
		t.Fatalf("approvals = %+v", report.Approvals)
	}
	if report.Summary.Rollbacks != 1 {
		t.Fatalf("rollbacks = %d", report.Summary.Rollbacks)
	}
}

func TestParseRangeRejectsUnknown(t *testing.T) {
	if _, _, ok := ParseRange("2h"); ok {
		t.Fatal("2h should be rejected")
	}
	for _, raw := range []string{"", "24h", "7d", "30d"} {
		if _, _, ok := ParseRange(raw); !ok {
			t.Fatalf("%q rejected", raw)
		}
	}
}

func TestEstimateCostLeavesUnknownUnpriced(t *testing.T) {
	if _, ok := EstimateCost("mystery-model", 10, 10); ok {
		t.Fatal("unknown model was priced")
	}
	got, ok := EstimateCost("gpt-4o-mini", 1000, 100)
	if !ok || got <= 0 {
		t.Fatalf("cost = %d/%v", got, ok)
	}
}
