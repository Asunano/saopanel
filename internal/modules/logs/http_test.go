package logs

// HTTP-level tests: the admin gate, the 422 mapping for summary refusals, and
// the header flush that lets an EventSource open before its first line.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/approval"
)

// adminHandler is the test stand-in for the router's role middleware: the real
// server derives the role from the session, the module handler only reads it.
func adminHandler(m *Module) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.HTTP().ServeHTTP(w, r.WithContext(approval.WithRole(r.Context(), "admin")))
	})
}

func TestHTTPRequiresAdmin(t *testing.T) {
	m := New(Deps{})
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sources", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != "logs_admin_required" {
		t.Fatalf("code = %q, want logs_admin_required", body.Error.Code)
	}

	rec = httptest.NewRecorder()
	adminHandler(m).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sources", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("admin status = %d, want 200", rec.Code)
	}
}

func TestSummaryRejectsNonFileWith422(t *testing.T) {
	m := New(Deps{})
	if err := m.AddSource(Source{ID: "panel", Title: "panel", Kind: KindJournal, Unit: "saopanel"}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	adminHandler(m).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/summary?source=panel", nil))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", rec.Code)
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != "not_file" {
		t.Fatalf("code = %q, want not_file", body.Error.Code)
	}
}

func TestSummaryRejectsErrorStreamWith422(t *testing.T) {
	path := filepath.Join(t.TempDir(), "blog.error.log")
	if err := os.WriteFile(path, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New(Deps{})
	if err := m.AddSource(Source{ID: "blog-error", Title: "blog", Kind: KindFile, Path: path, Stream: "error"}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	adminHandler(m).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/summary?source=blog-error", nil))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"not_access_log"`) {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

// A resume at EOF has no line to send yet. The response headers must still
// reach the browser immediately, otherwise EventSource stays in "connecting"
// until the first 15s heartbeat.
func TestTailFlushesHeadersAtEOF(t *testing.T) {
	path := writeLog(t, 1, "boot")
	m := New(Deps{})
	if err := m.AddSource(Source{ID: "app", Title: "app", Kind: KindFile, Path: path}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(adminHandler(m))
	defer srv.Close()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	req, _ := http.NewRequest(
		http.MethodGet,
		srv.URL+"/tail?source=app&offset="+strconv.FormatInt(info.Size(), 10),
		nil,
	)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("headers were not flushed within the client timeout: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("content-type = %q", ct)
	}
}
