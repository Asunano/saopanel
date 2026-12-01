package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func postAuthJSON(t *testing.T, h http.Handler, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	addTestCSRF(req)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}
