package site

import (
	"strings"
	"testing"

	"saopanel/internal/paths"
)

// v2Data is the template input used by the TLS tests. The ports differ from
// the production defaults on purpose: the test must prove that the injected
// deployment ports reach the file without being stored in the site row.
func v2Data() TemplateData {
	return TemplateData{
		ID:            "blog",
		Domains:       []string{"example.com", "www.example.com"},
		Root:          paths.SiteRoot("blog"),
		Listen:        80,
		HTTPListen:    5002,
		TLSListen:     8443,
		LogBase:       paths.SiteLogs() + "/blog",
		ChallengeRoot: paths.Acme(),
		CertPath:      paths.Certs() + "/example.com/fullchain.pem",
		KeyPath:       paths.Certs() + "/example.com/privkey.pem",
	}
}

// TestStaticV2HTTPOnlyHasTheChallenge: the HTTP block exists by itself and a
// certificate authority can write its token before any certificate exists.
func TestStaticV2HTTPOnlyHasTheChallenge(t *testing.T) {
	tpl, err := Lookup(TemplateStatic, 2)
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	d := v2Data()
	conf, _, err := RenderTemplate(tpl, d)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if n := strings.Count(conf, "server {"); n != 1 {
		t.Fatalf("server blocks = %d, want 1:\n%s", n, conf)
	}
	if strings.Contains(conf, " ssl;") {
		t.Fatalf("an HTTP-only site rendered a TLS listener:\n%s", conf)
	}
	if !strings.Contains(conf, "listen 5002;") {
		t.Fatalf("the injected HTTP port did not reach the file:\n%s", conf)
	}
	for _, want := range []string{
		"location ^~ /.well-known/acme-challenge/ {",
		"root " + d.ChallengeRoot + ";",
		"try_files $uri =404;",
	} {
		if !strings.Contains(conf, want) {
			t.Fatalf("the HTTP block is missing %q:\n%s", want, conf)
		}
	}
	if strings.Contains(conf, "Strict-Transport-Security") {
		t.Fatalf("HSTS is on by default:\n%s", conf)
	}
}

// TestStaticV2TLSRendersExactlyTwoBlocks: a certificate turns the same site
// into one HTTP block plus one TLS block, and no more.
func TestStaticV2TLSRendersExactlyTwoBlocks(t *testing.T) {
	tpl, err := Lookup(TemplateStatic, 2)
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	d := v2Data()
	d.TLS = true
	conf, _, err := RenderTemplate(tpl, d)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if n := strings.Count(conf, "server {"); n != 2 {
		t.Fatalf("server blocks = %d, want 2:\n%s", n, conf)
	}
	if n := strings.Count(conf, " ssl;"); n != 1 {
		t.Fatalf("TLS listeners = %d, want 1:\n%s", n, conf)
	}
	for _, want := range []string{
		"listen 5002;",
		"listen 8443 ssl;",
		"ssl_certificate " + d.CertPath + ";",
		"ssl_certificate_key " + d.KeyPath + ";",
	} {
		if !strings.Contains(conf, want) {
			t.Fatalf("the TLS configuration is missing %q:\n%s", want, conf)
		}
	}
	if strings.Contains(conf, "Strict-Transport-Security") {
		t.Fatalf("HSTS is on by default:\n%s", conf)
	}
}

// TestStaticV2ForceHTTPSKeepsTheChallengeOpen: the redirect applies to the
// site, not to the one path the certificate authority has to reach.
func TestStaticV2ForceHTTPSKeepsTheChallengeOpen(t *testing.T) {
	tpl, err := Lookup(TemplateStatic, 2)
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	d := v2Data()
	d.TLS = true
	d.ForceHTTPS = true
	conf, _, err := RenderTemplate(tpl, d)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if !strings.Contains(conf, "return 301 https://$host:8443$request_uri;") {
		t.Fatalf("the test TLS port is not in the redirect:\n%s", conf)
	}
	if !strings.Contains(conf, "location ^~ /.well-known/acme-challenge/") {
		t.Fatalf("the challenge location disappeared under force HTTPS:\n%s", conf)
	}
}

// TestStaticV2HSTSIsOptIn: the header appears only when the operator turns it
// on, and it belongs to the TLS block.
func TestStaticV2HSTSIsOptIn(t *testing.T) {
	tpl, err := Lookup(TemplateStatic, 2)
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	d := v2Data()
	d.TLS = true
	d.HSTS = true
	conf, _, err := RenderTemplate(tpl, d)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if !strings.Contains(conf, `add_header Strict-Transport-Security "max-age=31536000" always;`) {
		t.Fatalf("the HSTS header is missing:\n%s", conf)
	}
	if n := strings.Count(conf, "Strict-Transport-Security"); n != 1 {
		t.Fatalf("HSTS appears %d times, want once in the TLS block:\n%s", n, conf)
	}
}

// TestPHPV2UsesTheUnixSocketAndChallenge: the PHP template keeps its fastcgi
// pass and gains the challenge that makes a certificate possible.
func TestPHPV2UsesTheUnixSocketAndChallenge(t *testing.T) {
	tpl, err := Lookup(TemplatePHP, 2)
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	d := v2Data()
	d.PHPVersion = "8.3"
	conf, _, err := RenderTemplate(tpl, d)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	for _, want := range []string{
		"fastcgi_pass unix:" + PHPSocketForOrEmpty("8.3") + ";",
		"location ^~ /.well-known/acme-challenge/",
		"root " + d.ChallengeRoot + ";",
	} {
		if !strings.Contains(conf, want) {
			t.Fatalf("the PHP v2 configuration is missing %q:\n%s", want, conf)
		}
	}
}

// TestProxyV2CarriesAllUpstreamForms: TCP, unix and full http(s) URL
// upstreams all get the proxy_pass form nginx expects, and every shape carries
// the challenge. An https upstream also enables SNI.
func TestProxyV2CarriesAllUpstreamForms(t *testing.T) {
	tpl, err := Lookup(TemplateProxy, 2)
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	cases := []struct {
		upstream string
		want     string
		wantSSL  bool
	}{
		{"127.0.0.1:9000", "proxy_pass http://127.0.0.1:9000;", false},
		{"unix:/run/app.sock", "proxy_pass http://unix:/run/app.sock:/;", false},
		{"https://ai-one.losn.cc/", "proxy_pass https://ai-one.losn.cc/;", true},
		{"https://example.com:8443/base/", "proxy_pass https://example.com:8443/base/;", true},
	}
	for _, c := range cases {
		t.Run(c.upstream, func(t *testing.T) {
			d := v2Data()
			d.Upstream = c.upstream
			conf, _, err := RenderTemplate(tpl, d)
			if err != nil {
				t.Fatalf("render: %v", err)
			}
			if !strings.Contains(conf, c.want) {
				t.Fatalf("the configuration is missing %q:\n%s", c.want, conf)
			}
			if got := strings.Contains(conf, "proxy_ssl_server_name on;"); got != c.wantSSL {
				t.Fatalf("proxy_ssl_server_name present=%v, want %v:\n%s", got, c.wantSSL, conf)
			}
			wantHost := "proxy_set_header Host $host;"
			if strings.HasPrefix(c.upstream, "http://") || strings.HasPrefix(c.upstream, "https://") {
				wantHost = "proxy_set_header Host $proxy_host;"
			}
			if !strings.Contains(conf, wantHost) {
				t.Fatalf("configuration is missing %q:\n%s", wantHost, conf)
			}
			if !strings.Contains(conf, "location ^~ /.well-known/acme-challenge/") {
				t.Fatalf("the proxy site has no challenge location:\n%s", conf)
			}
		})
	}
}

// TestCheckRenderedAcceptsOnlyTheTwoShapes: the hard boundary from the S3
// design. A TLS-only block is not a site; two HTTP blocks are two sites.
func TestCheckRenderedAcceptsOnlyTheTwoShapes(t *testing.T) {
	http := "server { listen 80; server_name a.example; }"
	tls := "server { listen 443 ssl; server_name a.example; }"
	cases := []struct {
		name string
		conf string
		ok   bool
	}{
		{"HTTP only", http, true},
		{"HTTP plus TLS", http + "\n" + tls, true},
		{"TLS only", tls, false},
		{"two HTTP blocks", http + "\n" + http, false},
		{"two TLS blocks", tls + "\n" + tls, false},
		{"three blocks", http + "\n" + tls + "\n" + http, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := CheckRendered(c.conf)
			if c.ok && err != nil {
				t.Fatalf("refused: %v", err)
			}
			if !c.ok && err == nil {
				t.Fatal("accepted")
			}
		})
	}
}

// TestTemplateDataForPortsKeepsThePortsOutOfTheRow: the deployment's ports
// reach the renderer; the site row still says 80.
func TestTemplateDataForPortsKeepsThePortsOutOfTheRow(t *testing.T) {
	s := Site{ID: "blog", Domains: []string{"example.com"}, Root: paths.SiteRoot("blog"), Listen: 80}
	d := TemplateDataForPorts(s, "", 5002, 8443, "/tmp/acme")
	if d.HTTPListen != 5002 || d.TLSListen != 8443 {
		t.Fatalf("ports = %d/%d, want 5002/8443", d.HTTPListen, d.TLSListen)
	}
	if s.Listen != 80 {
		t.Fatalf("TemplateDataForPorts changed the site row: %+v", s)
	}
	if d.ChallengeRoot != "/tmp/acme" {
		t.Fatalf("challenge root = %q", d.ChallengeRoot)
	}
}
