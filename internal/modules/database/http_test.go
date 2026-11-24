package database

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTP(t *testing.T) {
	h := newHarness(t)
	srv := httptest.NewServer(h.module.HTTP())
	defer srv.Close()
	post := func(path, body string) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("post %s: %v", path, err)
		}
		return resp
	}
	resp := post("/databases", `{"id":"app","engine":"sqlite","sqlite_path":`+quoteJSON(h.target)+`}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("register status = %d", resp.StatusCode)
	}
	resp.Body.Close()
	resp = post("/databases/app/query", `{"sql":"SELECT 1"}`)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("disabled query status = %d", resp.StatusCode)
	}
	resp.Body.Close()
	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/databases/app/query-enabled", strings.NewReader(`{"enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("enable status = %v %v", resp, err)
	}
	resp.Body.Close()
	resp = post("/databases/app/query", `{"sql":"SELECT 1 AS ok"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("query status = %d", resp.StatusCode)
	}
	resp.Body.Close()
}

func quoteJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
