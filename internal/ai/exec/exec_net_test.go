package exec

// Network diagnostic tools: /v1/net probe bodies and DNS query encoding, plus
// the existing site loopback probe.

import (
	"net/http"
	"strings"
	"testing"
)

func TestNetProbeToolsMapToRoutes(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	if _, err := ts.invoke(t, "net.ping", `{"host":"example.com"}`); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodPost || c.path != "/v1/net/probe" {
		t.Fatalf("ping call = %s %s", c.method, c.path)
	}
	requireNoApproval(t, c)
	body := decodeBody(t, c)
	if body["kind"] != "ping" || body["host"] != "example.com" || len(body) != 2 {
		t.Fatalf("ping body = %v", body)
	}
	if _, err := ts.invoke(t, "net.ping", `{"host":"::1","timeout_ms":2000}`); err != nil {
		t.Fatal(err)
	}
	body = decodeBody(t, l.last())
	if body["host"] != "::1" || body["timeout_ms"] != float64(2000) {
		t.Fatalf("ping ipv6 body = %v", body)
	}
	if _, err := ts.invoke(t, "net.tcp_check", `{"host":"10.0.0.5","port":443,"timeout_ms":1500}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	if c.method != http.MethodPost || c.path != "/v1/net/probe" {
		t.Fatalf("tcp call = %s %s", c.method, c.path)
	}
	requireNoApproval(t, c)
	body = decodeBody(t, c)
	if body["kind"] != "tcp" || body["host"] != "10.0.0.5" ||
		body["port"] != float64(443) || body["timeout_ms"] != float64(1500) {
		t.Fatalf("tcp body = %v", body)
	}
	if _, err := ts.invoke(t, "net.http_probe",
		`{"url":"https://example.com/health","method":"HEAD","timeout_ms":3000}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	if c.method != http.MethodPost || c.path != "/v1/net/probe" {
		t.Fatalf("http call = %s %s", c.method, c.path)
	}
	requireNoApproval(t, c)
	body = decodeBody(t, c)
	if body["kind"] != "http" || body["url"] != "https://example.com/health" ||
		body["method"] != "HEAD" || body["timeout_ms"] != float64(3000) {
		t.Fatalf("http body = %v", body)
	}
	if _, err := ts.invoke(t, "net.http_probe", `{"url":"http://example.com/"}`); err != nil {
		t.Fatal(err)
	}
	if body = decodeBody(t, l.last()); body["method"] != "GET" {
		t.Fatalf("default http method = %v", body["method"])
	}
}

func TestNetDNSAndSiteProbeMapToRoutes(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	if _, err := ts.invoke(t, "net.dns", `{"name":"example.com","type":"mx"}`); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodGet || c.path != "/v1/net/dns" {
		t.Fatalf("dns call = %s %s", c.method, c.path)
	}
	requireQuery(t, c, map[string]string{"name": "example.com", "type": "MX"})
	requireNoApproval(t, c)
	if _, err := ts.invoke(t, "net.dns", `{"name":"example.com"}`); err != nil {
		t.Fatal(err)
	}
	requireQuery(t, l.last(), map[string]string{"name": "example.com", "type": "A"})
	if _, err := ts.invoke(t, "site.probe", `{"id":"shop"}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	if c.method != http.MethodPost || c.path != "/v1/sites/shop/probe" {
		t.Fatalf("site probe call = %s %s", c.method, c.path)
	}
	requireNoApproval(t, c)
	if len(c.body) != 0 {
		t.Fatalf("site probe sent body %s", c.body)
	}
}

func TestNetArgsRejectInjectionAndBounds(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	bad := []struct{ tool, args string }{
		{"net.ping", `{}`},
		{"net.ping", `{"host":"-c 5"}`},
		{"net.ping", `{"host":"example.com;id"}`},
		{"net.ping", `{"host":"http://example.com"}`},
		{"net.ping", `{"host":"example.com","timeout_ms":0}`},
		{"net.ping", `{"host":"example.com","timeout_ms":500}`},
		{"net.ping", `{"host":"fe80::1%eth0"}`},
		{"net.ping", `{"host":"example.com","timeout_ms":10001}`},
		{"net.ping", `{"host":"example.com","extra":1}`},
		{"net.tcp_check", `{"host":"example.com","port":0}`},
		{"net.tcp_check", `{"host":"example.com","port":65536}`},
		{"net.tcp_check", `{"host":"bad host","port":80}`},
		{"net.http_probe", `{"url":"ftp://example.com/"}`},
		{"net.http_probe", `{"url":"http://user:pass@example.com/"}`},
		{"net.http_probe", `{"url":"/relative"}`},
		{"net.http_probe", `{"url":"https://example.com/","method":"POST"}`},
		{"net.http_probe", `{"url":"https://example.com/","timeout_ms":10001}`},
		{"net.dns", `{"name":"example.com","type":"PTR"}`},
		{"net.dns", `{"name":"bad name"}`},
		{"site.probe", `{"id":"../x"}`},
	}
	for _, tc := range bad {
		if _, err := ts.invoke(t, tc.tool, tc.args); err == nil ||
			!strings.Contains(err.Error(), "args_invalid") {
			t.Fatalf("%s %s = %v, want args_invalid", tc.tool, tc.args, err)
		}
	}
	if len(l.calls) != 0 {
		t.Fatalf("rejected net args reached the node: %+v", l.calls)
	}
}
