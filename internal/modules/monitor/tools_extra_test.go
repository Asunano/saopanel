package monitor

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	corestore "saopanel/internal/core/store"
	"saopanel/internal/metrics"
	"saopanel/pkg/tool"
)

type captureAudit struct {
	mu     sync.Mutex
	events []audit.Event
}

func (c *captureAudit) Emit(_ context.Context, ev audit.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, ev)
}

func (c *captureAudit) named(event string) []audit.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]audit.Event, 0, len(c.events))
	for _, ev := range c.events {
		if ev.Event == event {
			out = append(out, ev)
		}
	}
	return out
}

func captureAuditSink(t *testing.T) *captureAudit {
	t.Helper()
	sink := &captureAudit{}
	audit.SetSink(sink)
	t.Cleanup(func() { audit.SetSink(nil) })
	return sink
}

type fakeChannelTester struct {
	err error
	got metrics.Channel
}

func (f *fakeChannelTester) Test(_ context.Context, ch metrics.Channel) error {
	f.got = ch
	return f.err
}

func adminToolCtx(actor string) context.Context {
	ctx := approval.WithRole(context.Background(), "admin")
	return approval.WithActor(ctx, actor)
}

func viewerToolCtx() context.Context {
	return approval.WithRole(context.Background(), "viewer")
}

func findMonitorTool(t *testing.T, m *Module, name string) tool.Tool {
	t.Helper()
	for _, tl := range m.Tools() {
		if tl.Name == name {
			return tl
		}
	}
	t.Fatalf("tool %s not found", name)
	return tool.Tool{}
}

func emptyMonitorModule(t *testing.T) (*Module, time.Time) {
	t.Helper()
	db, err := corestore.Open(context.Background(), filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Unix(1_700_000_000, 0).UTC()
	m := New(Deps{DB: db.SQL(), Now: func() time.Time { return now }})
	return m, now
}

func TestMonitorExtraToolsRiskAndContract(t *testing.T) {
	m := New(Deps{})
	want := map[string]tool.Risk{
		"monitor.overview":       tool.RiskRead,
		"monitor.rule_update":    tool.RiskWrite,
		"monitor.channels":       tool.RiskRead,
		"monitor.channel_create": tool.RiskWrite,
		"monitor.channel_update": tool.RiskWrite,
		"monitor.channel_delete": tool.RiskDestructive,
		"monitor.channel_test":   tool.RiskWrite,
	}
	for name, risk := range want {
		tl := findMonitorTool(t, m, name)
		if tl.Risk != risk {
			t.Fatalf("%s risk=%v want %v", name, tl.Risk, risk)
		}
		if tl.Validate == nil {
			t.Fatalf("%s has no Validate", name)
		}
		if tl.Risk.NeedsApproval() == (risk == tool.RiskRead) {
			t.Fatalf("%s approval mismatch", name)
		}
		if risk == tool.RiskRead && !tl.Idempotent {
			t.Fatalf("%s must be idempotent", name)
		}
	}
}

func TestToolOverviewNormalAndEmpty(t *testing.T) {
	m, _, now := monitorFixture(t)
	out, err := findMonitorTool(t, m, "monitor.overview").
		Call(adminToolCtx("alice"), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	ov, ok := out.(overviewResponse)
	if !ok {
		t.Fatalf("overview type = %T", out)
	}
	if ov.Count != 1 || len(ov.Nodes) != 1 || ov.LatestSample != now.Unix() {
		t.Fatalf("overview = %+v", ov)
	}
	empty, _ := emptyMonitorModule(t)
	out, err = findMonitorTool(t, empty, "monitor.overview").
		Call(adminToolCtx("alice"), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	ov = out.(overviewResponse)
	if ov.Count != 0 || len(ov.Nodes) != 0 || ov.LatestSample != 0 {
		t.Fatalf("empty overview = %+v", ov)
	}
	if _, err := findMonitorTool(t, empty, "monitor.overview").
		Call(adminToolCtx("alice"), json.RawMessage(`{"node":"n1"}`)); err == nil {
		t.Fatal("unknown overview arg accepted")
	}
}

func TestToolOverviewViewerGate(t *testing.T) {
	m, _, _ := monitorFixture(t)
	_, err := findMonitorTool(t, m, "monitor.overview").
		Call(viewerToolCtx(), json.RawMessage(`{}`))
	if metrics.CodeOf(err) != codeAdminRequired {
		t.Fatalf("viewer err = %v", err)
	}
}

func TestToolRuleUpdateValidationAndSuccess(t *testing.T) {
	m, store, now := monitorFixture(t)
	sink := captureAuditSink(t)
	rule, err := store.CreateRule(context.Background(), metrics.RuleInput{
		Name: "cpu-old", Metric: "cpu", Operator: "gt", Threshold: 80,
	}, now.Unix())
	if err != nil {
		t.Fatal(err)
	}
	tl := findMonitorTool(t, m, "monitor.rule_update")
	bad := []string{
		`{"id":"` + rule.ID + `","name":"x","metric":"cpu","operator":"gt","threshold":1,"extra":true}`,
		`{"id":"","name":"x","metric":"cpu","operator":"gt","threshold":1}`,
		`{"id":"` + rule.ID + `","name":"x","metric":"bogus","operator":"gt","threshold":1}`,
	}
	for _, raw := range bad {
		if err := tl.Validate(json.RawMessage(raw)); err == nil {
			t.Fatalf("Validate accepted %s", raw)
		}
	}
	body := `{"id":"` + rule.ID + `","name":"cpu-new","metric":"cpu",` +
		`"operator":"gte","threshold":90,"duration_sec":120,` +
		`"severity":"critical","channel_ids":["c1"],"enabled":false}`
	out, err := tl.Call(adminToolCtx("alice"), json.RawMessage(body))
	if err != nil {
		t.Fatal(err)
	}
	got := out.(metrics.Rule)
	if got.Name != "cpu-new" || got.Operator != "gte" || got.Threshold != 90 ||
		got.DurationSec != 120 || got.Severity != "critical" || got.Enabled {
		t.Fatalf("updated rule = %+v", got)
	}
	if stored, _ := store.GetRule(context.Background(), rule.ID); stored.Name != "cpu-new" || stored.Enabled {
		t.Fatalf("stored rule = %+v", stored)
	}
	events := sink.named("monitor.rule.update")
	if len(events) != 1 || events[0].Actor != "alice" || events[0].Extra["rule_id"] != rule.ID {
		t.Fatalf("audit = %+v", events)
	}
}

func TestToolRuleUpdateErrorsAndGate(t *testing.T) {
	m, store, now := monitorFixture(t)
	rule, err := store.CreateRule(context.Background(), metrics.RuleInput{
		Name: "r1", Metric: "mem", Operator: "gt", Threshold: 90,
	}, now.Unix())
	if err != nil {
		t.Fatal(err)
	}
	tl := findMonitorTool(t, m, "monitor.rule_update")
	body := `{"id":"` + rule.ID + `","name":"r1","metric":"mem","operator":"gt","threshold":95}`
	if _, err := tl.Call(viewerToolCtx(), json.RawMessage(body)); metrics.CodeOf(err) != codeAdminRequired {
		t.Fatalf("viewer err = %v", err)
	}
	missing := `{"id":"rule-missing","name":"r1","metric":"mem","operator":"gt","threshold":95}`
	if _, err := tl.Call(adminToolCtx("alice"), json.RawMessage(missing)); metrics.CodeOf(err) != "monitor_rule_not_found" {
		t.Fatalf("missing rule err = %v", err)
	}
}
