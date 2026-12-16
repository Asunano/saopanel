package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func testHandler() http.Handler {
	return New(Options{
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Version: "test",
		Commit:  "deadbeef",
		DataDir: "/tmp/p1",
	})
}

func TestHealth(t *testing.T) {
	rec := httptest.NewRecorder()
	testHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/health", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("content-type = %q", ct)
	}

	var got healthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !got.OK || got.Version != "test" || got.DB != "ok" {
		t.Fatalf("unexpected body: %+v", got)
	}
}

type failingPinger struct{}

func (failingPinger) Ping(context.Context) error { return errors.New("ping failed") }

func TestHealthReportsDBFailure(t *testing.T) {
	h := New(Options{
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Version: "test",
		DB:      failingPinger{},
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/health", nil))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	var got healthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.OK || got.DB != "error" {
		t.Fatalf("unexpected body: %+v", got)
	}
}

func TestHealthIncludesPanelTLS(t *testing.T) {
	h := New(Options{
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Version: "test",
		PanelTLS: func() PanelTLSStatus {
			return PanelTLSStatus{
				Enabled:    true,
				Running:    true,
				Listen:     ":8443",
				CertSource: "self-signed",
				SelfSigned: true,
				CertFile:   "/tmp/panel-tls.crt",
				Warning:    "trust warning",
			}
		},
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/health", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var got healthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.PanelTLS == nil || !got.PanelTLS.Running || got.PanelTLS.Listen != ":8443" {
		t.Fatalf("panel_tls = %+v", got.PanelTLS)
	}
}

func TestUnknownPathIsJSON(t *testing.T) {
	rec := httptest.NewRecorder()
	testHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nope", nil))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	var got errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.OK || got.Error.Code != "not_found" {
		t.Fatalf("unexpected body: %+v", got)
	}
}

func TestSecurityHeaders(t *testing.T) {
	rec := httptest.NewRecorder()
	testHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/health", nil))

	if rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatal("missing X-Frame-Options")
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing nosniff")
	}
}

// TestRetiredDomainRoutesAreNotFound pins the P7-2 end state: the old module
// mounts are gone, not gated. A request under a retired domain must fall
// through to the /api JSON 404, never a 410/503 that would imply a switch.
func TestRetiredDomainRoutesAreNotFound(t *testing.T) {
	h := testHandler()
	for _, path := range []string{
		"/api/file/roots",
		"/api/cron/tasks",
		"/api/site/sites",
		"/api/appstore/apps",
		"/api/database/servers",
		"/api/redis/status",
		"/api/system/services",
		"/api/takeover/runtimes",
		"/api/takeover/nginx",
		"/api/v1/takeover/runtimes",
		"/api/v1/takeover/nginx",
		"/api/nodes/n1/v1/takeover/runtimes",
		"/api/nodes/n1/v1/takeover/nginx",
	} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(method, path, nil)
			if method != http.MethodGet {
				addTestCSRF(req)
			}
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("%s %s = %d, want 404: %s", method, path, rec.Code, rec.Body.String())
			}
			var got errorEnvelope
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("%s %s decode: %v", method, path, err)
			}
			if got.OK || got.Error.Code != "not_found" {
				t.Fatalf("%s %s body = %+v, want not_found", method, path, got)
			}
		}
	}
}

// TestRetiredTakeoverPageIsNotFound pins the P9-1 page removal: /takeover must
// be a 404 at the HTTP layer, not the SPA fallback (which would load the shell
// and let the client-side catch-all redirect home, hiding the removal).
func TestRetiredTakeoverPageIsNotFound(t *testing.T) {
	h := testHandler()
	for _, path := range []string{"/takeover", "/takeover/"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s = %d, want 404: %s", path, rec.Code, rec.Body.String())
		}
		var got errorEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("GET %s decode: %v", path, err)
		}
		if got.OK || got.Error.Code != "page_removed" {
			t.Fatalf("GET %s body = %+v, want page_removed", path, got)
		}
	}
}
