package site

// The proxy template.
//
// It renders the configuration a reverse proxy needs: a proxy_pass to an
// upstream, the Host and X-Real-IP headers a backend expects, and the
// WebSocket upgrade headers.
//
// What it does NOT do is prove that the upstream answers. S2 is the
// configuration layer; whether the service behind the proxy is running is
// the operator's business, and the probe is how they find out.
//
// The upstream address is the one value here that comes from outside, so it
// is the one value that is checked hardest. It accepts these shapes:
//
//	host:port                 a TCP upstream over HTTP
//	unix:/path                a unix socket over HTTP
//	http://host[:port][/path] an HTTP upstream (path is forwarded)
//	https://host[:port][/path] an HTTPS upstream (SNI enabled)
//
// Every shape is whole-string validated, so a host with a semicolon in it or a
// path that is not absolute is refused - not escaped, not quoted. A refused
// upstream never reaches the configuration file, which is the only place it
// could do harm.

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

func init() {
	Register(Template{
		ID:      TemplateProxy,
		Version: 1,
		Render:  renderProxy,
	})
}

// upstreamHostPort matches a TCP upstream: a hostname or address and a port.
var upstreamHostPort = regexp.MustCompile(`^[A-Za-z0-9._-]+:\d{1,5}$`)

// upstreamHost matches a hostname or IPv4 literal (IPv6 comes through url.Parse
// and is checked with net.ParseIP).
var upstreamHost = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// upstreamUnix matches a unix socket upstream.
var upstreamUnix = regexp.MustCompile(`^unix:/[A-Za-z0-9._/-]+$`)

// upstreamPath matches the path of a URL upstream. The delimiter characters
// that would end an nginx directive (semicolon, braces, whitespace, '#') are
// deliberately absent; a refused path is never quoted into the file.
var upstreamPath = regexp.MustCompile(`^/[A-Za-z0-9._~%/:@-]*$`)

// upstreamMaxLen bounds the value before it is parsed. An upstream address is
// a hostname and path, not a document; a megabyte of URL is not a config value.
const upstreamMaxLen = 2048

// NormalizeUpstream checks an upstream address and returns its canonical form.
//
// The accepted forms are host:port, unix:/path, and full http(s)://host[:port][/path]
// URLs. A full URL keeps its scheme and path so nginx forwards to the website
// the operator named (for example https://ai-one.losn.cc/). Query strings,
// fragments and userinfo are refused: proxy_pass has no use for them and they
// are the characters most likely to be used for config injection.
func NormalizeUpstream(raw string) (string, error) {
	u := strings.TrimSpace(raw)
	if u == "" {
		return "", &Error{CodeName: "template_var_missing", Msg: "a proxy site needs an upstream"}
	}
	if len(u) > upstreamMaxLen {
		return "", &Error{CodeName: "template_var_invalid",
			Msg: fmt.Sprintf("upstream is longer than %d bytes", upstreamMaxLen)}
	}
	if upstreamHostPort.MatchString(u) {
		host, port, _ := strings.Cut(u, ":")
		if host == "" {
			return "", &Error{CodeName: "template_var_invalid", Msg: "the upstream has no host"}
		}
		if err := validateUpstreamPort(port); err != nil {
			return "", err
		}
		return u, nil
	}
	if upstreamUnix.MatchString(u) {
		return u, nil
	}
	if strings.HasPrefix(strings.ToLower(u), "http://") ||
		strings.HasPrefix(strings.ToLower(u), "https://") {
		return normalizeUpstreamURL(u)
	}
	return "", &Error{CodeName: "template_var_invalid",
		Msg: fmt.Sprintf("%q is not an upstream: use http://host[:port][/path], https://host[:port][/path], host:port or unix:/path", raw)}
}

func validateUpstreamPort(port string) error {
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return &Error{CodeName: "template_var_invalid",
			Msg: fmt.Sprintf("upstream port %q is not a TCP port", port)}
	}
	return nil
}

func normalizeUpstreamURL(raw string) (string, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", &Error{CodeName: "template_var_invalid",
			Msg: fmt.Sprintf("%q is not a valid upstream URL", raw)}
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" || parsed.User != nil || parsed.Opaque != "" ||
		parsed.Host == "" {
		return "", &Error{CodeName: "template_var_invalid",
			Msg: fmt.Sprintf("%q is not an upstream URL: use http:// or https:// and a host", raw)}
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", &Error{CodeName: "template_var_invalid",
			Msg: fmt.Sprintf("%q is not an upstream URL: query strings and fragments are not accepted", raw)}
	}
	host := parsed.Hostname()
	if host == "" || (net.ParseIP(host) == nil && !upstreamHost.MatchString(host)) {
		return "", &Error{CodeName: "template_var_invalid",
			Msg: fmt.Sprintf("%q has an invalid upstream host", raw)}
	}
	if port := parsed.Port(); port != "" {
		if err := validateUpstreamPort(port); err != nil {
			return "", err
		}
	}
	path := parsed.EscapedPath()
	if path != "" && !upstreamPath.MatchString(path) {
		return "", &Error{CodeName: "template_var_invalid",
			Msg: fmt.Sprintf("%q has characters outside the allowed upstream path", raw)}
	}
	hostport := host
	if strings.Contains(host, ":") {
		hostport = "[" + host + "]"
	}
	if port := parsed.Port(); port != "" {
		hostport = net.JoinHostPort(host, port)
	}
	return scheme + "://" + hostport + path, nil
}

// proxyTarget is the value nginx expects after proxy_pass.
//
// nginx requires a URL scheme for both TCP and unix upstreams. A unix socket
// also needs the trailing :/ form; writing the bare host:port or socket path
// makes `nginx -t` reject the file. Full http(s) upstreams already carry their
// scheme and optional path, so they pass through unchanged.
func proxyTarget(upstream string) string {
	if strings.HasPrefix(upstream, "unix:") {
		return "http://" + upstream + ":/"
	}
	if strings.HasPrefix(upstream, "http://") || strings.HasPrefix(upstream, "https://") {
		return upstream
	}
	return "http://" + upstream
}

// proxySSLConfig is the extra directive an HTTPS upstream needs inside the
// proxy location. Without proxy_ssl_server_name nginx omits SNI and HTTPS
// websites sharing one address answer with the wrong certificate or reject
// the handshake. HTTP upstreams get no extra directive.
func proxySSLConfig(target string) string {
	if strings.HasPrefix(target, "https://") {
		return "\n        proxy_ssl_server_name on;"
	}
	return ""
}

// proxyHostHeader keeps the public Host for a legacy host:port/unix backend
// (apps commonly expect the site's own name), while a full URL names an origin
// website whose virtual host expects its own name. Without the latter,
// proxying an external site sends the panel's site domain and shared hosts
// answer 418/404 instead of the page.
func proxyHostHeader(upstream string) string {
	if strings.HasPrefix(upstream, "http://") || strings.HasPrefix(upstream, "https://") {
		return "proxy_set_header Host $proxy_host;"
	}
	return "proxy_set_header Host $host;"
}

// ProxyCommonConf is the shared configuration the proxy template relies on.
//
// The WebSocket upgrade needs a `map`, and a `map` is only allowed in the
// http context - not inside a server block. So it lives in its own file,
// 00-common.conf, next to the site files, and the agent manages it.
//
// It is written only when a proxy site exists, and it is the same bytes
// every time: a file whose contents change with no reason is a file whose
// diff tells the operator nothing.
const ProxyCommonConf = `# Managed by saopanel; do not edit. Shared by the proxy sites.
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}
`

// renderProxy renders a reverse proxy site.
func renderProxy(d TemplateData) (string, error) {
	if err := checkCommon(d); err != nil {
		return "", err
	}
	upstream, err := NormalizeUpstream(d.Upstream)
	if err != nil {
		return "", err
	}
	target := proxyTarget(upstream)
	ssl := proxySSLConfig(target)
	hostHeader := proxyHostHeader(upstream)
	name := strings.Join(d.Domains, " ")
	var b strings.Builder
	fmt.Fprintf(&b, `# Generated by saopanel for site %s. Do not edit: the next save replaces this file.
# The model is the row in sp_sites; this file is its rendering.
# The upstream is %s. Whether it answers is the probe's business, not the
# configuration's.
server {
    listen %d;
    server_name %s;

    access_log %s.access.log;
    error_log  %s.error.log warn;

    location / {
        proxy_pass %s;
        proxy_http_version 1.1;%s

        %s
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;

        # A WebSocket handshake starts as an ordinary request and is only a
        # WebSocket after the upgrade. $connection_upgrade comes from the
        # map in 00-common.conf.
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;

        proxy_read_timeout 300s;
        proxy_send_timeout 300s;
    }

    # Keep .git, .env and friends unreadable even when they land in the root.
    location ~ /\.(?!well-known) {
        deny all;
    }
}
`, d.ID, upstream, d.Listen, name, d.LogBase, d.LogBase, target, ssl, hostHeader)
	return b.String(), nil
}
