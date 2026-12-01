package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func networkHandler(allowed, trusted []string) http.Handler {
	return New(Options{
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		DevMode:        true,
		AllowedIPs:     allowed,
		TrustedProxies: trusted,
	})
}

func doFrom(h http.Handler, method, path, remote, xff string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.RemoteAddr = remote
	if xff != "" {
		req.Header.Set("X-Forwarded-For", xff)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAllowedIPsBlocksAndAllows(t *testing.T) {
	h := networkHandler([]string{"203.0.113.0/24"}, nil)

	if rec := doFrom(h, http.MethodGet, "/nope", "198.51.100.7:4321", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("unlisted source = %d, want 403 (%s)", rec.Code, rec.Body.String())
	} else {
		var body errorEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Error.Code != "ip_not_allowed" {
			t.Fatalf("code = %q", body.Error.Code)
		}
	}
	if rec := doFrom(h, http.MethodGet, "/nope", "203.0.113.7:4321", ""); rec.Code == http.StatusForbidden {
		t.Fatal("listed source was blocked")
	}
	if rec := doFrom(h, http.MethodGet, "/nope", "127.0.0.1:4321", ""); rec.Code == http.StatusForbidden {
		t.Fatal("loopback rescue path was blocked")
	}
	if rec := doFrom(h, http.MethodGet, "/nope", "[::1]:4321", ""); rec.Code == http.StatusForbidden {
		t.Fatal("IPv6 loopback rescue path was blocked")
	}
	if rec := doFrom(h, http.MethodGet, "/nope", "[2001:db8::7]:4321", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("unlisted IPv6 source = %d, want 403", rec.Code)
	}
}

func TestAllowedIPsExemptsHealthAndAgent(t *testing.T) {
	h := networkHandler([]string{"203.0.113.0/24"}, nil)
	for _, path := range []string{"/healthz", "/api/health"} {
		if rec := doFrom(h, http.MethodGet, path, "198.51.100.7:4321", ""); rec.Code != http.StatusOK {
			t.Fatalf("%s = %d, want 200", path, rec.Code)
		}
	}
	if rec := doFrom(h, http.MethodGet, "/agent", "198.51.100.7:4321", ""); rec.Code == http.StatusForbidden {
		t.Fatal("/agent must be exempt from allowed_ips")
	}
}

func TestAllowedIPsUsesTrustedProxyChain(t *testing.T) {
	h := networkHandler(
		[]string{"203.0.113.0/24"},
		[]string{"127.0.0.1/32", "10.0.0.0/24"},
	)

	// The socket peer is not a proxy: a forged header cannot whitelist it.
	if rec := doFrom(h, http.MethodGet, "/nope", "198.51.100.8:4321", "203.0.113.9"); rec.Code != http.StatusForbidden {
		t.Fatalf("untrusted peer spoofed XFF: %d, want 403", rec.Code)
	}
	// Trusted loopback proxy, client is outside the allowlist.
	if rec := doFrom(h, http.MethodGet, "/nope", "127.0.0.1:4321", "198.51.100.8"); rec.Code != http.StatusForbidden {
		t.Fatalf("trusted proxy client: %d, want 403", rec.Code)
	}
	// Trusted loopback proxy, client is inside the allowlist.
	if rec := doFrom(h, http.MethodGet, "/nope", "127.0.0.1:4321", "203.0.113.9"); rec.Code == http.StatusForbidden {
		t.Fatal("trusted proxy client inside the allowlist was blocked")
	}
	// Right-to-left: 10.0.0.4 is trusted, 198.51.100.8 is the first
	// untrusted hop, so the forged 203.0.113.99 on the left is ignored.
	if rec := doFrom(h, http.MethodGet, "/nope", "10.0.0.2:4321",
		"203.0.113.99, 198.51.100.8, 10.0.0.4"); rec.Code != http.StatusForbidden {
		t.Fatalf("prepended XFF was trusted: %d, want 403", rec.Code)
	}
}

func TestInvalidNetworkPolicyFailsClosed(t *testing.T) {
	h := networkHandler([]string{"not-an-ip"}, nil)
	if rec := doFrom(h, http.MethodGet, "/nope", "203.0.113.7:4321", ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("invalid config = %d, want 503", rec.Code)
	}
	if rec := doFrom(h, http.MethodGet, "/api/health", "203.0.113.7:4321", ""); rec.Code != http.StatusOK {
		t.Fatalf("health must stay reachable: %d", rec.Code)
	}
}

func TestIsTrustedProxy(t *testing.T) {
	cases := []struct {
		name    string
		remote  string
		trusted []string
		want    bool
	}{
		{name: "default loopback", remote: "127.0.0.1:4321", want: true},
		{name: "default IPv6 loopback", remote: "[::1]:4321", want: true},
		{name: "default rejects public", remote: "198.51.100.7:4321"},
		{name: "trusted CIDR", remote: "10.2.3.4:4321", trusted: []string{"10.0.0.0/8"}, want: true},
		{name: "trusted single IP", remote: "203.0.113.9:4321", trusted: []string{"203.0.113.9"}, want: true},
		{name: "untrusted peer", remote: "198.51.100.7:4321", trusted: []string{"10.0.0.0/8"}},
		{name: "explicit empty list", remote: "127.0.0.1:4321", trusted: []string{}},
		{name: "invalid config fails closed", remote: "127.0.0.1:4321", trusted: []string{"not-an-ip"}},
		{name: "invalid remote", remote: "not-an-ip", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := Options{TrustedProxies: tc.trusted}
			if got := o.isTrustedProxy(tc.remote); got != tc.want {
				t.Fatalf("isTrustedProxy(%q) = %v, want %v", tc.remote, got, tc.want)
			}
		})
	}
}
