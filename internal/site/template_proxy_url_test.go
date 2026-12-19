package site

// Full http(s) URL upstreams: a reverse proxy must be able to forward to a
// website, not only a bare host:port backend. These pin the parser, the target
// nginx receives, and the SNI directive an HTTPS upstream needs.

import (
	"strings"
	"testing"
)

// TestProxyTargetForURL: a full http(s) upstream already carries the scheme
// and path nginx must receive; it is passed through unchanged.
func TestProxyTargetForURL(t *testing.T) {
	for _, want := range []string{"https://ai-one.losn.cc/", "https://example.com:8443/base/", "http://example.com/api"} {
		if got := proxyTarget(want); got != want {
			t.Fatalf("proxyTarget(%q) = %q, want unchanged", want, got)
		}
	}
}

// TestProxyTemplateCarriesAnHTTPSWebsite: an https upstream keeps its scheme
// and path, and asks nginx to send SNI so shared hosting/TLS virtual hosts
// present the right certificate.
func TestProxyTemplateCarriesAnHTTPSWebsite(t *testing.T) {
	tpl, err := Lookup(TemplateProxy, 1)
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	d := staticData()
	d.Upstream = "https://ai-one.losn.cc/"
	conf, _, err := RenderTemplate(tpl, d)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	for _, want := range []string{
		"proxy_pass https://ai-one.losn.cc/;",
		"proxy_ssl_server_name on;",
		"proxy_set_header Host $proxy_host;",
	} {
		if !strings.Contains(conf, want) {
			t.Fatalf("the configuration is missing %q:\n%s", want, conf)
		}
	}

	d.Upstream = "127.0.0.1:9000"
	plain, _, err := RenderTemplate(tpl, d)
	if err != nil {
		t.Fatalf("render plain: %v", err)
	}
	if strings.Contains(plain, "proxy_ssl_server_name") {
		t.Fatalf("an http upstream got an ssl directive:\n%s", plain)
	}
}

// TestUpstreamAcceptedShapes: a proxy upstream can be host:port, unix:/path,
// or a full http(s) URL (a reverse proxy must be able to forward to a website,
// including an HTTPS one with a path). Everything else, in particular anything
// a semicolon or query could end, is refused.
func TestUpstreamAcceptedShapes(t *testing.T) {
	cases := []struct {
		in   string
		ok   bool
		note string
	}{
		{"127.0.0.1:9000", true, "a tcp upstream"},
		{"backend.internal:8080", true, "a named host"},
		{"unix:/run/app.sock", true, "a unix socket"},
		{"http://example.com", true, "an http website"},
		{"https://ai-one.losn.cc/", true, "an https website"},
		{"https://example.com:8443/base/", true, "an https website with port and path"},
		{"http://127.0.0.1:9000/api", true, "an http upstream with a path"},
		{"http://[::1]:9000/", true, "an IPv6 upstream"},
		{"127.0.0.1", false, "no port"},
		{"127.0.0.1:0", false, "port zero"},
		{"127.0.0.1:65536", false, "port over 65535"},
		{"127.0.0.1:9000; deny all;", false, "an injected directive"},
		{"127.0.0.1:9000 # comment", false, "a trailing comment"},
		{"unix:relative.sock", false, "a relative socket path"},
		{"", false, "empty"},
		{"ftp://example.com", false, "a non-http scheme"},
		{"http://", false, "a scheme without a host"},
		{"http://user@example.com/", false, "userinfo"},
		{"https://example.com/?q=1", false, "a query string"},
		{"https://example.com/#frag", false, "a fragment"},
		{"https://example.com/a;b", false, "a semicolon in the path"},
	}
	for _, c := range cases {
		t.Run(c.note, func(t *testing.T) {
			_, err := NormalizeUpstream(c.in)
			if c.ok && err != nil {
				t.Fatalf("%q was refused: %v", c.in, err)
			}
			if !c.ok && err == nil {
				t.Fatalf("%q was accepted", c.in)
			}
		})
	}
}
