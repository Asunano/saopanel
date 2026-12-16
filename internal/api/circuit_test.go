package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"saopanel/internal/core/registry"
	"saopanel/internal/core/supervisor"
	"saopanel/internal/panelnav"
)

type probeModule struct {
	name    string
	stopped chan struct{}
}

func (p *probeModule) Name() string                      { return p.name }
func (p *probeModule) Meta() registry.Meta               { return registry.Meta{Title: p.name} }
func (p *probeModule) Depends() []string                 { return nil }
func (p *probeModule) Register(*registry.Registry) error { return nil }
func (p *probeModule) Start(context.Context) error       { return nil }
func (p *probeModule) Stop(context.Context) error {
	p.stopped <- struct{}{}
	return nil
}

// probeRegistry wires the two probe modules into their own catalog: the sidebar
// comes from panelnav, so fake module names need matching pages.
func probeRegistry(t *testing.T) *registry.Registry {
	t.Helper()
	nav, err := panelnav.New([]panelnav.Page{
		{Key: "flaky", Path: "/flaky", Component: "flaky", Title: "flaky", Icon: "box", Order: 1, Group: "测试", Enabled: true},
		{Key: "other", Path: "/other", Component: "other", Title: "other", Icon: "box", Order: 2, Group: "测试", Enabled: true},
	})
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	return registry.NewWithNav(nav)
}

// TestCircuitBreakerDisablesOnlyTheBrokenModule is the HTTP-level half of the
// M1-A acceptance: three panics from one module take it off the roster while
// /api/modules and the rest of the panel keep answering 200.
func TestCircuitBreakerDisablesOnlyTheBrokenModule(t *testing.T) {
	reg := probeRegistry(t)
	flaky := &probeModule{name: "flaky", stopped: make(chan struct{}, 1)}
	other := &probeModule{name: "other", stopped: make(chan struct{}, 1)}
	for _, m := range []registry.Module{flaky, other} {
		if err := reg.Register(m); err != nil {
			t.Fatal(err)
		}
	}
	sup := supervisor.New(supervisor.Options{Registry: reg, Logger: slog.Default()})
	defer sup.Close()

	for i := 0; i < 3; i++ {
		select {
		case <-sup.Go("flaky", "work", func(context.Context) { panic("boom") }):
		case <-time.After(2 * time.Second):
			t.Fatal("panic task did not finish")
		}
	}
	select {
	case <-flaky.stopped:
	case <-time.After(time.Second):
		t.Fatal("broken module was not stopped")
	}

	h := New(Options{DevMode: true, Modules: reg, Logger: slog.Default()})
	req := httptest.NewRequest(http.MethodGet, "/api/modules", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("modules status = %d", rec.Code)
	}
	var body modulesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	seen := map[string]moduleView{}
	for _, m := range body.Modules {
		seen[m.Name] = m
	}
	if seen["flaky"].Enabled || seen["flaky"].Health != "unhealthy" {
		t.Fatalf("flaky = %+v, want disabled/unhealthy", seen["flaky"])
	}
	if !seen["other"].Enabled || seen["other"].Health != "ok" {
		t.Fatalf("other = %+v, want enabled/ok", seen["other"])
	}

	req = httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz status = %d after circuit open", rec.Code)
	}
}
