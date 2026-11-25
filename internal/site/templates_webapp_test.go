package site

import (
	"strings"
	"testing"
)

func TestPHPWebAppRendersBasicAuthOutsideTheChallenge(t *testing.T) {
	tpl, err := Lookup(TemplatePHPWebApp, 2)
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	d := v2Data()
	d.PHPVersion = "8.3"
	d.AuthFile = "/var/lib/saopanel/webapps/phpmyadmin/htpasswd"
	d.TLS = true
	d.ForceHTTPS = true
	conf, _, err := RenderTemplate(tpl, d)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	// The HTTP block's PHP location is unreachable while force HTTPS redirects,
	// but it still renders the auth lines. The TLS block has two protected
	// locations. Three is the complete count.
	if n := strings.Count(conf, "auth_basic_user_file /var/lib/saopanel/webapps/phpmyadmin/htpasswd;"); n != 3 {
		t.Fatalf("auth_user_file appears %d times, want three protected locations:\n%s", n, conf)
	}
	if !strings.Contains(conf, "fastcgi_pass unix:/var/run/saopanel/php/php-fpm83.sock;") {
		t.Fatalf("the Web App lost its PHP socket:\n%s", conf)
	}
	challenge := locationBlock(conf, "location ^~ /.well-known/acme-challenge/")
	if challenge == "" {
		t.Fatalf("the challenge location is missing:\n%s", conf)
	}
	if strings.Contains(challenge, "auth_basic") {
		t.Fatalf("the ACME challenge is behind basic auth:\n%s", challenge)
	}
	if !strings.Contains(conf, "return 301 https://$host:8443$request_uri;") {
		t.Fatalf("force HTTPS is missing:\n%s", conf)
	}
}

func TestPHPWebAppRequiresAnAuthFile(t *testing.T) {
	tpl, err := Lookup(TemplatePHPWebApp, 2)
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	d := v2Data()
	d.PHPVersion = "8.3"
	if _, _, err := RenderTemplate(tpl, d); err == nil {
		t.Fatal("a Web App without an auth file rendered")
	}
}

// locationBlock returns the text from a location header through its matching
// closing brace. The template is indented and predictable, so a simple depth
// counter is enough for a test.
func locationBlock(conf, header string) string {
	start := strings.Index(conf, header)
	if start < 0 {
		return ""
	}
	end := strings.Index(conf[start:], "{")
	if end < 0 {
		return ""
	}
	depth := 0
	for i := start + end; i < len(conf); i++ {
		switch conf[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return conf[start : i+1]
			}
		}
	}
	return ""
}
