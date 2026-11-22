package site

import (
	"strings"
	"testing"
)

// TestNormalizeFillsTheDefaults: the panel offers "new site", so the model has
// to answer with a usable root and the one port S1 renders.
func TestNormalizeFillsTheDefaults(t *testing.T) {
	v, err := Normalize(Site{ID: "blog", Domains: []string{"Example.COM."}}, "")
	if err != nil {
		t.Fatal(err)
	}
	if v.Root != "/www/blog" {
		t.Fatalf("root = %q, want /www/blog", v.Root)
	}
	if v.Listen != 80 {
		t.Fatalf("listen = %d, want 80", v.Listen)
	}
	if v.Runtime != RuntimeStatic {
		t.Fatalf("runtime = %q, want static", v.Runtime)
	}
	if v.Domains[0] != "example.com" {
		t.Fatalf("domain = %q, want the lowercased, dot-stripped form", v.Domains[0])
	}
	if v.Name != "blog" {
		t.Fatalf("name = %q, want the id", v.Name)
	}
}

// TestNormalizeRefusesWhatItCannotRender: an accepted value that renders
// nothing is worse than a rejection, because the operator sees "saved".
//
// The php and proxy cases changed with S2: the runtimes are accepted now,
// but only with the settings they need. A php site without a PHP version and
// a proxy site without an upstream are still refused - and refused with the
// code that says why.
func TestNormalizeRefusesWhatItCannotRender(t *testing.T) {
	cases := []struct {
		name string
		in   Site
		code string
	}{
		{"php without a version", Site{ID: "a", Domains: []string{"a.example"}, Runtime: RuntimePHP}, "runtime_unavailable"},
		{"proxy without an upstream", Site{ID: "a", Domains: []string{"a.example"}, Runtime: RuntimeProxy}, "runtime_unavailable"},
		{"php with a bad version", Site{ID: "a", Domains: []string{"a.example"}, Runtime: RuntimePHP, PHPVersion: "eight"}, "template_var_invalid"},
		{"proxy with a bad upstream", Site{ID: "a", Domains: []string{"a.example"}, Runtime: RuntimeProxy, Upstream: "127.0.0.1:9000; deny all;"}, "template_var_invalid"},
		{"unknown runtime", Site{ID: "a", Domains: []string{"a.example"}, Runtime: "ruby"}, "runtime_invalid"},
		{"port", Site{ID: "a", Domains: []string{"a.example"}, Listen: 8080}, "listen_not_supported_in_s1"},
		{"force HTTPS without TLS", Site{ID: "a", Domains: []string{"a.example"}, ForceHTTPS: true}, "tls_required"},
		{"HSTS without TLS", Site{ID: "a", Domains: []string{"a.example"}, HSTS: true}, "tls_required"},
		{"TLS on template v1", Site{ID: "a", Domains: []string{"a.example"}, TLS: true, TemplateVersion: 1}, "template_version_invalid"},
		{"no domain", Site{ID: "a"}, "domain_required"},
		{"bad id", Site{ID: "A B", Domains: []string{"a.example"}}, "id_invalid"},
		{"bad domain", Site{ID: "a", Domains: []string{"not a host"}}, "domain_invalid"},
		{"root outside", Site{ID: "a", Domains: []string{"a.example"}, Root: "/etc"}, "root_outside_web_root"},
		{"root is web root", Site{ID: "a", Domains: []string{"a.example"}, Root: "/www"}, "root_invalid"},
		{"dot dot", Site{ID: "a", Domains: []string{"a.example"}, Root: "/www/../etc/passwd"}, "root_invalid"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Normalize(c.in, "")
			if err == nil {
				t.Fatal("accepted")
			}
			coded, ok := err.(interface{ Code() string })
			if !ok || coded.Code() != c.code {
				t.Fatalf("code = %v, want %s", err, c.code)
			}
		})
	}
}

// TestNormalizeAcceptsTheThreeRuntimes: S2 renders three templates, and the
// model accepts all three. A php site gets the php template and a proxy site
// the proxy one, at the version that template is currently at.
func TestNormalizeAcceptsTheThreeRuntimes(t *testing.T) {
	cases := []struct {
		runtime  Runtime
		extra    Site
		template string
		version  int
	}{
		{RuntimeStatic, Site{}, TemplateStatic, 2},
		{RuntimePHP, Site{PHPVersion: "8.2"}, TemplatePHP, 2},
		{RuntimeProxy, Site{Upstream: "127.0.0.1:9000"}, TemplateProxy, 2},
	}
	for _, c := range cases {
		t.Run(string(c.runtime), func(t *testing.T) {
			in := Site{ID: "a", Domains: []string{"a.example"}, Runtime: c.runtime}
			in.PHPVersion = c.extra.PHPVersion
			in.Upstream = c.extra.Upstream
			got, err := Normalize(in, "")
			if err != nil {
				t.Fatalf("normalize: %v", err)
			}
			if got.Template != c.template {
				t.Fatalf("template = %q, want %q", got.Template, c.template)
			}
			if got.TemplateVersion != c.version {
				t.Fatalf("template_version = %d, want %d", got.TemplateVersion, c.version)
			}
		})
	}
}

// TestNormalizeAcceptsVarWww: /var/www is the tree a Debian nginx already uses,
// so an operator who points a root there is not doing anything wrong.
func TestNormalizeAcceptsVarWww(t *testing.T) {
	v, err := Normalize(Site{ID: "a", Domains: []string{"a.example"}, Root: "/var/www/a/"}, "/www")
	if err != nil {
		t.Fatal(err)
	}
	if v.Root != "/var/www/a" {
		t.Fatalf("root = %q, want the trailing slash removed", v.Root)
	}
}

// TestRenderCarriesTheContract: the file says it is generated, listens where
// the model says, and keeps dotfiles out.
func TestRenderCarriesTheContract(t *testing.T) {
	v, err := Normalize(Site{ID: "blog", Domains: []string{"example.com", "www.example.com"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	conf, err := Render(v, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Do not edit",
		"listen 80;",
		"server_name example.com www.example.com;",
		"root /www/blog;",
		"access_log /var/log/saopanel/sites/blog.access.log;",
		"try_files $uri $uri/ =404;",
		`location ~ /\.(?!well-known)`,
	} {
		if !strings.Contains(conf, want) {
			t.Fatalf("rendered config is missing %q:\n%s", want, conf)
		}
	}
}

const dumpFixture = `# configuration file /etc/nginx/nginx.conf:
user www-data;
http {
    server {
        listen 80 default_server;
        server_name _;
        root /var/www/html;
    }
}
# configuration file /var/lib/saopanel/site-conf/blog.conf:
# Generated by saopanel for site blog. Do not edit: the next save replaces this file.
server {
    listen 80;
    server_name example.com www.example.com;

    root /www/blog;

    location / {
        try_files $uri $uri/ =404;
    }

    location ~ /\.(?!well-known) {
        deny all;
    }
}
# configuration file /etc/nginx/conf.d/legacy.conf:
server {
    listen 80;
    server_name old.example.com;
}
`

func blockFor(t *testing.T, blocks []ServerBlock, file string) ServerBlock {
	t.Helper()
	for _, b := range blocks {
		if b.File == file {
			return b
		}
	}
	t.Fatalf("no block for %s in %d parsed blocks", file, len(blocks))
	return ServerBlock{}
}

// TestParseDumpReadsOnlyTopLevelDirectives: a location's root is not the
// server's root, and reading it as one is how a site list lies about where the
// files are.
func TestParseDumpReadsOnlyTopLevelDirectives(t *testing.T) {
	blocks := ParseDump(dumpFixture)
	if len(blocks) != 3 {
		t.Fatalf("blocks = %d, want 3", len(blocks))
	}
	blog := blockFor(t, blocks, "/var/lib/saopanel/site-conf/blog.conf")
	if blog.Root != "/www/blog" {
		t.Fatalf("root = %q, want /www/blog", blog.Root)
	}
	if len(blog.ServerNames) != 2 || blog.ServerNames[1] != "www.example.com" {
		t.Fatalf("server_names = %v", blog.ServerNames)
	}
	if !blog.ListensOn(80) {
		t.Fatalf("listen %q should be port 80", blog.Listen)
	}
	if got := blockFor(t, blocks, "/etc/nginx/conf.d/legacy.conf").PrimaryDomain(); got != "old.example.com" {
		t.Fatalf("primary domain = %q", got)
	}
}

// TestParseDumpKeepsAServerInsideHttp: nginx.conf may declare a server in its
// own http block, and a dump of it shows the nesting. Missing it would make a
// served site look "missing" on the page.
func TestParseDumpKeepsAServerInsideHttp(t *testing.T) {
	conf := blockFor(t, ParseDump(dumpFixture), "/etc/nginx/nginx.conf")
	if conf.Listen != "80 default_server" || !conf.ListensOn(80) {
		t.Fatalf("default_server listen was not parsed: %+v", conf)
	}
	if conf.Root != "/var/www/html" {
		t.Fatalf("root = %q", conf.Root)
	}
}
