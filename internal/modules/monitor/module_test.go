package monitor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/nodehub"
	corestore "saopanel/internal/core/store"
	"saopanel/internal/metrics"
	"saopanel/pkg/protocol"
	"saopanel/pkg/tool"
)

type fakeNodes struct {
	list    []nodehub.NodeView
	history []protocol.Snapshot
}

func (f fakeNodes) List() []nodehub.NodeView { return f.list }

func (f fakeNodes) HistorySince(_ string, since time.Time) []protocol.Snapshot {
	out := make([]protocol.Snapshot, 0, len(f.history))
	for _, snap := range f.history {
		if snap.TakenAt >= since.Unix() {
			out = append(out, snap)
		}
	}
	return out
}

func monitorFixture(t *testing.T) (*Module, *metrics.Store, time.Time) {
	t.Helper()
	ctx := context.Background()
	db, err := corestore.Open(ctx, filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Unix(1_700_000_000, 0).UTC()
	m := New(Deps{DB: db.SQL(), Now: func() time.Time { return now }})
	snap := protocol.Snapshot{
		TakenAt: now.Unix(),
		CPU:     protocol.CPU{UsagePct: 42},
		Mem:     protocol.Mem{TotalKB: 1000, UsedKB: 250, UsedPct: 25},
		Disk:    protocol.Disk{TotalKB: 1000, UsedKB: 500, UsedPct: 50},
	}
	m.SetNodes(fakeNodes{list: []nodehub.NodeView{{
		ID: "n1", Name: "node-1", Status: "online", Snapshot: &snap,
	}}})
	store := metrics.NewStore(db.SQL(), nil)
	if err := store.InsertSample(ctx, metrics.SampleFromSnapshot("n1", snap, now)); err != nil {
		t.Fatal(err)
	}
	return m, store, now
}

func monitorRequest(method, target, body string, admin bool) *http.Request {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, target, nil)
	} else {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
	}
	role := "viewer"
	if admin {
		role = "admin"
	}
	return r.WithContext(approval.WithRole(r.Context(), role))
}

func TestOverviewAndHistoryHTTP(t *testing.T) {
	m, _, now := monitorFixture(t)
	for _, path := range []string{
		"/overview",
		"/history?node=n1&range=1h&step=auto",
	} {
		rec := httptest.NewRecorder()
		m.HTTP().ServeHTTP(rec, monitorRequest(http.MethodGet, path, "", true))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status=%d body=%s", path, rec.Code, rec.Body.String())
		}
	}
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec,
		monitorRequest(http.MethodGet, "/history?node=n1&range=1h", "", true))
	var history metrics.History
	if err := json.Unmarshal(rec.Body.Bytes(), &history); err != nil {
		t.Fatal(err)
	}
	if history.Node != "n1" || history.From != now.Add(-time.Hour).Unix() ||
		history.Count != 1 || history.Points[0].MemPct != 25 {
		t.Fatalf("history = %+v", history)
	}
}

func TestRuleHTTPAndAdminGate(t *testing.T) {
	m, _, _ := monitorFixture(t)
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, monitorRequest(http.MethodGet, "/alerts/rules", "", false))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer status = %d", rec.Code)
	}

	body := `{"name":"cpu","metric":"cpu","operator":"gt","threshold":80,"duration_sec":60,"severity":"warning"}`
	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, monitorRequest(http.MethodPost, "/alerts/rules", body, true))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", rec.Code, rec.Body.String())
	}
	var rule metrics.Rule
	if err := json.Unmarshal(rec.Body.Bytes(), &rule); err != nil || rule.Name != "cpu" {
		t.Fatalf("rule=%+v err=%v", rule, err)
	}
	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec,
		monitorRequest(http.MethodDelete, "/alerts/rules/"+rule.ID+"?confirm=cpu", "", true))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestToolsContract(t *testing.T) {
	m := New(Deps{})
	tools := m.Tools()
	want := []string{
		"monitor.history", "monitor.alerts.list", "monitor.alert_create",
		"monitor.alert_delete", "monitor.alert_ack",
		"monitor.overview", "monitor.rule_update", "monitor.channels",
		"monitor.channel_create", "monitor.channel_update",
		"monitor.channel_delete", "monitor.channel_test",
	}
	if len(tools) != len(want) {
		t.Fatalf("tools = %d", len(tools))
	}
	for i, name := range want {
		if tools[i].Name != name {
			t.Fatalf("tool[%d] = %s", i, tools[i].Name)
		}
	}
	if tools[3].Risk != tool.RiskDestructive {
		t.Fatalf("delete risk = %v", tools[3].Risk)
	}
}

func TestHistoryFallsBackToRingBeforeFirstSample(t *testing.T) {
	m, _, now := monitorFixture(t)
	snap := protocol.Snapshot{
		TakenAt: now.Unix(),
		CPU:     protocol.CPU{UsagePct: 33},
		Mem:     protocol.Mem{TotalKB: 100, UsedKB: 50},
	}
	m.SetNodes(fakeNodes{
		list:    []nodehub.NodeView{{ID: "n2", Name: "node-2", Status: "online", Snapshot: &snap}},
		history: []protocol.Snapshot{snap},
	})
	history, err := m.queryHistory(context.Background(), "n2", "1h", "auto")
	if err != nil {
		t.Fatal(err)
	}
	if history.Count != 1 || history.Points[0].CPU != 33 || history.Points[0].MemPct != 50 {
		t.Fatalf("history = %+v", history)
	}
}

func TestStartKeepsSamplingAfterStartReturns(t *testing.T) {
	ctx := context.Background()
	db, err := corestore.Open(ctx, filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Unix(1_700_000_000, 0).UTC()
	snap := protocol.Snapshot{
		TakenAt: now.Unix(),
		CPU:     protocol.CPU{UsagePct: 44},
		Mem:     protocol.Mem{TotalKB: 100, UsedKB: 50},
	}
	m := New(Deps{
		DB: db.SQL(), Now: func() time.Time { return now },
		SampleInterval: 10 * time.Millisecond, EvalInterval: time.Hour,
	})
	m.SetNodes(fakeNodes{
		list: []nodehub.NodeView{{ID: "n3", Name: "node-3", Status: "online", Snapshot: &snap}},
	})
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Stop(ctx) })
	store := metrics.NewStore(db.SQL(), nil)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		points, err := store.History(ctx, "n3", now.Unix()-10, now.Unix()+10, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(points) > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("sampler did not write after Start returned")
}
