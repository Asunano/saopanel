package config

import (
	"net/netip"
	"testing"
)

func TestNetworkPolicyAllowed(t *testing.T) {
	open, err := NewNetworkPolicy(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if open.Restricted() {
		t.Fatal("empty allowed_ips must not restrict")
	}
	if !open.Allowed(netip.MustParseAddr("198.51.100.7")) {
		t.Fatal("empty allowed_ips must allow a public address")
	}

	policy, err := NewNetworkPolicy(
		[]string{"203.0.113.0/24", "2001:db8::/32", "198.51.100.9"},
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, allowed := range []string{"203.0.113.7", "2001:db8::42", "198.51.100.9"} {
		if !policy.Allowed(netip.MustParseAddr(allowed)) {
			t.Fatalf("%s should be allowed", allowed)
		}
	}
	for _, denied := range []string{"203.0.114.7", "2001:db9::42", "198.51.100.10"} {
		if policy.Allowed(netip.MustParseAddr(denied)) {
			t.Fatalf("%s should be denied", denied)
		}
	}
	// Loopback remains the rescue path even when it is absent from the list.
	if !policy.Allowed(netip.MustParseAddr("127.0.0.1")) ||
		!policy.Allowed(netip.MustParseAddr("::1")) {
		t.Fatal("loopback must always be allowed")
	}
}

func TestNetworkPolicyClientAddrTrustChain(t *testing.T) {
	policy, err := NewNetworkPolicy(
		[]string{"203.0.113.0/24"},
		[]string{"127.0.0.1/32", "10.0.0.0/24"},
	)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		remote string
		xff    []string
		want   string
	}{
		{
			name:   "untrusted socket ignores forged header",
			remote: "198.51.100.20:5000",
			xff:    []string{"203.0.113.8"},
			want:   "198.51.100.20",
		},
		{
			name:   "trusted loopback uses client",
			remote: "127.0.0.1:5000",
			xff:    []string{"198.51.100.20"},
			want:   "198.51.100.20",
		},
		{
			name:   "rightmost untrusted hop wins",
			remote: "10.0.0.2:5000",
			xff:    []string{"203.0.113.99, 198.51.100.20, 10.0.0.3"},
			want:   "198.51.100.20",
		},
		{
			name:   "all hops trusted falls back to leftmost",
			remote: "127.0.0.1:5000",
			xff:    []string{"203.0.113.8, 10.0.0.3, 10.0.0.4"},
			want:   "203.0.113.8",
		},
		{
			name:   "IPv6 client",
			remote: "127.0.0.1:5000",
			xff:    []string{"2001:db8::7"},
			want:   "2001:db8::7",
		},
		{
			name:   "malformed chain is not trusted",
			remote: "127.0.0.1:5000",
			xff:    []string{"not-an-ip, 127.0.0.2"},
			want:   "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := policy.ClientIP(tc.remote, tc.xff); got != tc.want {
				t.Fatalf("ClientIP = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTrustedProxiesEmptyDisablesHeader(t *testing.T) {
	policy, err := NewNetworkPolicy(nil, []string{})
	if err != nil {
		t.Fatal(err)
	}
	if got := policy.ClientIP("127.0.0.1:5000", []string{"203.0.113.7"}); got != "127.0.0.1" {
		t.Fatalf("explicit empty trusted_proxies still trusted the header: %q", got)
	}
}

func TestLoadPreservesExplicitEmptyTrustedProxies(t *testing.T) {
	cfg, err := Load(writeTemp(t, "security:\n  trusted_proxies: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Security.TrustedProxies == nil || len(cfg.Security.TrustedProxies) != 0 {
		t.Fatalf("explicit empty list was lost: %#v", cfg.Security.TrustedProxies)
	}
	policy, err := NewNetworkPolicy(cfg.Security.AllowedIPs, cfg.Security.TrustedProxies)
	if err != nil {
		t.Fatal(err)
	}
	if got := policy.ClientIP("127.0.0.1:5000", []string{"203.0.113.7"}); got != "127.0.0.1" {
		t.Fatalf("trusted header after explicit empty list: %q", got)
	}
}

func TestNormalizeIPListRejectsInvalid(t *testing.T) {
	for _, value := range []string{"", "localhost", "10.0.0.0/33", "2001:db8::/129", "fe80::1%eth0"} {
		if _, err := NormalizeIPList("security.allowed_ips", []string{value}); err == nil {
			t.Fatalf("%q must be rejected", value)
		}
	}
	got, err := NormalizeIPList("security.trusted_proxies", []string{" 203.0.113.7 ", "2001:db8::/32"})
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != "203.0.113.7/32" || got[1] != "2001:db8::/32" {
		t.Fatalf("normalized = %#v", got)
	}
}

func TestLoadValidatesNetworkLists(t *testing.T) {
	if _, err := Load(writeTemp(t, "security:\n  allowed_ips: [\"not-an-ip\"]\n")); err == nil {
		t.Fatal("invalid security.allowed_ips must fail startup")
	}
	if _, err := Load(writeTemp(t, "security:\n  trusted_proxies: [\"10.0.0.0/99\"]\n")); err == nil {
		t.Fatal("invalid security.trusted_proxies must fail startup")
	}
}
