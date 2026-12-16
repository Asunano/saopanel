package api

import (
	"net/http"
	"testing"

	"saopanel/internal/bff"
)

// TestAgentWriteForwardsIdempotencyKey pins the browser -> panel hop. The panel
// does not mint the key: a browser value reaches the BFF unchanged, and a call
// without one leaves the header absent.
func TestAgentWriteForwardsIdempotencyKey(t *testing.T) {
	cases := []struct{ name, key string }{
		{"present", "idem-panel-1"},
		{"absent", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status: http.StatusOK, Body: []byte(`{"ok":true}`),
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			hdr := map[string]string{}
			if tc.key != "" {
				hdr["Idempotency-Key"] = tc.key
			}
			rec := doAgentWrite(t, h, http.MethodPut,
				"/api/nodes/n1/v1/files/content?path=%2Fsrv%2Fapp.txt", "hello", hdr)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.calls != 1 {
				t.Fatalf("bff calls = %d, want 1", client.calls)
			}
			if got := client.req.Header.Get("Idempotency-Key"); got != tc.key {
				t.Fatalf("forwarded Idempotency-Key = %q, want %q", got, tc.key)
			}
		})
	}
}
