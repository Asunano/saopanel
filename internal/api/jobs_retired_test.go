package api

// P7-4: the panel-owned job queue is gone. These routes used to be 403; they
// must now be indistinguishable from any other retired endpoint (404), so a
// stale client cannot mistake "forbidden" for "still there".

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPanelJobRoutesAreRetired(t *testing.T) {
	h := New(Options{DevMode: true})
	cases := []struct {
		name, method, path string
	}{
		{"list", http.MethodGet, "/api/jobs"},
		{"get", http.MethodGet, "/api/jobs/j1"},
		{"logs", http.MethodGet, "/api/jobs/j1/logs"},
		{"create", http.MethodPost, "/api/jobs"},
		{"cancel", http.MethodPost, "/api/jobs/j1/cancel"},
		{"retry", http.MethodPost, "/api/jobs/j1/retry"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
			if rec.Code != http.StatusNotFound {
				t.Fatalf("%s %s = %d, want 404: %s", tc.method, tc.path, rec.Code, rec.Body.String())
			}
			if code := decodedErrorCode(t, rec); code != "not_found" {
				t.Fatalf("%s %s error code = %q, want not_found", tc.method, tc.path, code)
			}
		})
	}
}
