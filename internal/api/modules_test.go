package api

// P7-1 acceptance: /api/modules is projected from the static panelnav catalog,
// so the SPA still receives the full navigation when no domain module is
// registered (or after P7 deletes one). This handler test uses only the
// registry, which is the decoupling the plan requires: api never imports a
// domain module.

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"saopanel/internal/core/registry"
)

func TestModulesEndpointServesCatalogWithoutModules(t *testing.T) {
	h := New(Options{DevMode: true, Modules: registry.New(), Logger: slog.Default()})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/modules", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("modules status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var body modulesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode modules: %v", err)
	}
	if len(body.Modules) != 14 {
		t.Fatalf("modules = %d, want the 14 catalog pages", len(body.Modules))
	}
	if len(body.Disabled) != 0 {
		t.Fatalf("disabled = %v, want none", body.Disabled)
	}
	wantGroups := []string{"概览", "站点", "运维", "系统", "安全", "智能"}
	if len(body.Groups) != len(wantGroups) {
		t.Fatalf("groups = %v, want %v", body.Groups, wantGroups)
	}
	for i := range wantGroups {
		if body.Groups[i] != wantGroups[i] {
			t.Fatalf("groups = %v, want %v", body.Groups, wantGroups)
		}
	}

	byName := make(map[string]moduleView, len(body.Modules))
	for _, m := range body.Modules {
		byName[m.Name] = m
	}
	if got := byName["dashboard"]; got.Path != "/dashboard" || got.Component != "home" || got.Title != "首页" || !got.Enabled {
		t.Fatalf("dashboard = %+v", got)
	}
	// site is the first page P7-3 deletes; its menu must already be independent
	// of the module (none is registered in this test).
	if got := byName["site"]; got.Path != "/site" || got.Component != "site" || !got.Enabled {
		t.Fatalf("site = %+v, want catalog page", got)
	}
}
