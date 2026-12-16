package bff

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestDoForwardsIdempotencyKey pins the browser -> BFF hop: the key is on the
// positive header whitelist and is forwarded verbatim. It also pins that the
// BFF never invents one for a call that did not carry it.
func TestDoForwardsIdempotencyKey(t *testing.T) {
	cases := []struct{ name, key string }{
		{"present", "idem-browser-1"},
		{"absent", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r.Header.Get("Idempotency-Key")
				_, _ = io.WriteString(w, `{"ok":true}`)
			}))
			defer srv.Close()

			h := http.Header{}
			if tc.key != "" {
				h.Set("Idempotency-Key", tc.key)
			}
			c := New(writeToken(t, "token-idem", 0o600), testLogger())
			if _, err := c.Do(context.Background(), srv.URL, ProxyRequest{
				Method: http.MethodPut, Path: "/v1/files/content", Header: h,
			}); err != nil {
				t.Fatalf("Do: %v", err)
			}
			if got != tc.key {
				t.Fatalf("agent saw Idempotency-Key %q, want %q", got, tc.key)
			}
		})
	}
}
