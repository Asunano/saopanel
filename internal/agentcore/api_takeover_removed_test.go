package agentcore

// P9-1: the host-runtime takeover surface is gone. The agent routes must be
// indistinguishable from any other retired endpoint (404), not gated: a stale
// panel would otherwise mistake a 401/403/503 for "still there".

import (
	"net/http"
	"testing"
)

func TestTakeoverRoutesAreNotFound(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/v1/takeover"},
		{http.MethodGet, "/v1/takeover/runtimes"},
		{http.MethodPost, "/v1/takeover/nginx"},
		{http.MethodPost, "/v1/takeover/nginx/apply"},
	} {
		rec := apiDo(t, s, tc.method, tc.path, apiTestToken, "")
		wantAPIError(t, rec, http.StatusNotFound, "not_found")
	}
}
