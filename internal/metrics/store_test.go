package metrics

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/nodehub"
	corestore "saopanel/internal/core/store"
	"saopanel/pkg/protocol"
)

func testStore(t *testing.T) (*Store, *sql.DB) {
	t.Helper()
	ctx := context.Background()
	db, err := corestore.Open(ctx, filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewStore(db.SQL(), nil), db.SQL()
}

func TestHistoryDownsamplesAndComputesPercentages(t *testing.T) {
	store, _ := testStore(t)
	ctx := context.Background()
	base := int64(1_700_000_000)
	for _, sample := range []Sample{
		{NodeID: "n1", TS: base, CPU: 10, MemUsedKB: 100, MemTotalKB: 1000, DiskUsedKB: 20, DiskTotalKB: 100},
		{NodeID: "n1", TS: base + 30, CPU: 30, MemUsedKB: 300, MemTotalKB: 1000, DiskUsedKB: 40, DiskTotalKB: 100},
		{NodeID: "n1", TS: base + 60, CPU: 50, MemUsedKB: 500, MemTotalKB: 1000, DiskUsedKB: 60, DiskTotalKB: 100},
	} {
		if err := store.InsertSample(ctx, sample); err != nil {
			t.Fatal(err)
		}
	}
	points, err := store.History(ctx, "n1", base, base+120, 60)
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 2 {
		t.Fatalf("points = %+v", points)
	}
	if points[0].CPU != 20 || points[0].MemPct != 20 || points[0].DiskPct != 30 {
		t.Fatalf("first point = %+v", points[0])
	}
	if points[1].CPU != 50 || points[1].MemPct != 50 {
		t.Fatalf("second point = %+v", points[1])
	}
	if latest, err := store.Latest(ctx); err != nil || latest != base+60 {
		t.Fatalf("latest = %d err=%v", latest, err)
	}
}

func TestRuleCRUDAndEvents(t *testing.T) {
	store, _ := testStore(t)
	ctx := context.Background()
	enabled := true
	rule, err := store.CreateRule(ctx, RuleInput{
		Name: "CPU high", Metric: "cpu", Operator: "gt", Threshold: 80,
		DurationSec: 120, Severity: "critical", Enabled: &enabled,
	}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if rule.ChannelIDs == nil || len(rule.ChannelIDs) != 0 {
		t.Fatalf("empty channel ids = %#v", rule.ChannelIDs)
	}
	rules, err := store.ListRules(ctx)
	if err != nil || len(rules) != 1 || rules[0].Name != "CPU high" {
		t.Fatalf("rules = %+v err=%v", rules, err)
	}
	update := RuleInput{
		Name: "CPU very high", Metric: "cpu", Operator: "gte", Threshold: 90,
		DurationSec: 60, Severity: "critical",
	}
	updated, err := store.UpdateRule(ctx, rule.ID, update, 200)
	if err != nil || updated.Name != "CPU very high" || updated.Enabled != true {
		t.Fatalf("updated = %+v err=%v", updated, err)
	}

	ev, err := store.CreateEvent(ctx, Event{
		RuleID: rule.ID, RuleName: rule.Name, NodeID: "n1", Metric: "cpu",
		Operator: "gt", Threshold: 80, Value: 91, Severity: "critical",
		Status: "firing", StartedAt: 300, UpdatedAt: 300,
	})
	if err != nil {
		t.Fatal(err)
	}
	open, ok, err := store.OpenEvent(ctx, rule.ID, "n1")
	if err != nil || !ok || open.ID != ev.ID {
		t.Fatalf("open = %+v ok=%v err=%v", open, ok, err)
	}
	acked, err := store.AckEvent(ctx, ev.ID, 310)
	if err != nil || acked.Status != "acknowledged" {
		t.Fatalf("acked = %+v err=%v", acked, err)
	}
	if n, err := store.ResolveOpenEvent(ctx, rule.ID, "n1", 320); err != nil || n != 1 {
		t.Fatalf("resolve n=%d err=%v", n, err)
	}
	if err := store.DeleteRule(ctx, rule.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetRule(ctx, rule.ID); CodeOf(err) != "monitor_rule_not_found" {
		t.Fatalf("deleted rule err = %v", err)
	}
}

func TestChannelValidationAndCRUD(t *testing.T) {
	store, _ := testStore(t)
	ctx := context.Background()
	if err := ValidateWebhookURL("http://example.com/hook"); err == nil {
		t.Fatal("public http webhook accepted")
	}
	if err := ValidateWebhookURL("http://127.0.0.1:9000/hook"); err != nil {
		t.Fatalf("loopback http: %v", err)
	}
	if err := ValidateWebhookURL("https://hooks.example.com/x"); err != nil {
		t.Fatalf("https: %v", err)
	}
	ch, err := store.CreateChannel(ctx, ChannelInput{
		Name: "ops", Kind: "webhook", URL: "https://hooks.example.com/x",
	}, 100)
	if err != nil {
		t.Fatal(err)
	}
	ch.URL = ""
	if _, err := store.UpdateChannel(ctx, ch.ID, ChannelInput{
		Name: "ops", Kind: "webhook", URL: "http://evil.example.com/x",
	}, 101); err == nil {
		t.Fatal("public http update accepted")
	}
	if _, err := store.GetChannel(ctx, ch.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteChannel(ctx, ch.ID); err != nil {
		t.Fatal(err)
	}
}

func evalFixture(t *testing.T) (*Store, *protocol.Snapshot, func() []nodehub.NodeView, time.Time) {
	t.Helper()
	store, _ := testStore(t)
	now := time.Unix(1_700_000_000, 0).UTC()
	snap := &protocol.Snapshot{
		TakenAt: now.Unix(),
		CPU:     protocol.CPU{UsagePct: 91},
		Mem:     protocol.Mem{TotalKB: 1000, UsedKB: 500, UsedPct: 50},
		Disk:    protocol.Disk{TotalKB: 100, UsedKB: 40, UsedPct: 40},
		Load:    protocol.Load{One: 2},
	}
	list := func() []nodehub.NodeView {
		return []nodehub.NodeView{{
			ID: "n1", Name: "node-1", Status: "online", Snapshot: snap,
		}}
	}
	return store, snap, list, now
}

func TestSamplerWritesPoint(t *testing.T) {
	store, snap, list, now := evalFixture(t)
	ctx := context.Background()
	sampler := &Sampler{
		Store: store, List: list, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now: func() time.Time { return now },
	}
	sampler.sampleOnce(ctx)
	points, err := store.History(ctx, "n1", now.Unix()-10, now.Unix()+10, 30)
	if err != nil || len(points) != 1 || points[0].CPU != 91 {
		t.Fatalf("points = %+v err=%v", points, err)
	}
	_ = snap
}

func TestEvaluatorDeduplicatesAndSuppressesClosed(t *testing.T) {
	store, snap, list, now := evalFixture(t)
	ctx := context.Background()
	enabled := true
	rule, err := store.CreateRule(ctx, RuleInput{
		Name: "cpu", Metric: "cpu", Operator: "gt", Threshold: 80,
		Severity: "warning", Enabled: &enabled,
	}, now.Unix())
	if err != nil {
		t.Fatal(err)
	}
	eval := &Evaluator{
		Store: store, List: list, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now: func() time.Time { return now },
	}
	eval.EvaluateOnce(ctx)
	if n, _ := store.CountOpenEvents(ctx); n != 1 {
		t.Fatalf("open events = %d", n)
	}
	eval.EvaluateOnce(ctx)
	if n, _ := store.CountOpenEvents(ctx); n != 1 {
		t.Fatalf("duplicate events = %d", n)
	}
	open, ok, err := store.OpenEvent(ctx, rule.ID, "n1")
	if err != nil || !ok {
		t.Fatalf("open = %+v ok=%v err=%v", open, ok, err)
	}
	if _, err := store.CloseEvent(ctx, open.ID, now.Unix()); err != nil {
		t.Fatal(err)
	}
	eval.MarkClosed(rule.ID, "n1")
	eval.EvaluateOnce(ctx)
	if n, _ := store.CountOpenEvents(ctx); n != 0 {
		t.Fatalf("manually closed event reopened: %d", n)
	}
	snap.CPU.UsagePct = 10
	eval.EvaluateOnce(ctx)
	if n, _ := store.CountOpenEvents(ctx); n != 0 {
		t.Fatalf("resolved events = %d", n)
	}
	snap.CPU.UsagePct = 91
	eval.EvaluateOnce(ctx)
	if n, _ := store.CountOpenEvents(ctx); n != 1 {
		t.Fatalf("new episode after recovery = %d", n)
	}
	if _, err := store.GetRule(ctx, rule.ID); err != nil {
		t.Fatal(err)
	}
}
