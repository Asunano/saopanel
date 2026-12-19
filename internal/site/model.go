// Package site is the site model and its nginx config: validation, rendering,
// and the parser for `nginx -T` output.
//
// M3 S1 is deliberately narrow: static sites only, port 80 only, no PHP, no
// proxy, no TLS. The file is the source of truth; the model indexes it. Nothing
// here writes to the host's nginx tree: the include pointer lives in the panel
// root, and the agent writes it.
package site

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"saopanel/internal/paths"
)

// Runtime is how nginx serves the site. S1 supports static only; php and proxy
// are named so the model and the error message do not need a rewrite later.
type Runtime string

const (
	RuntimeStatic Runtime = "static"
	RuntimePHP    Runtime = "php"
	RuntimeProxy  Runtime = "proxy"
)

// Site is one row plus what the list needs to render it.
type Site struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Category string   `json:"category"`
	Domains  []string `json:"domains"`
	Root     string   `json:"root"`
	Runtime  Runtime  `json:"runtime"`
	// Listen is the port nginx binds. S1 publishes 80 only.
	Listen int `json:"listen"`
	// Version is the version of the site's configuration that is current.
	// It moves only when a change is committed, and it never moves backwards.
	Version int `json:"version"`
	// Template is the template the configuration is rendered from, and
	// TemplateVersion is that template's own version. A template change is a
	// change like any other: it gets a version, and it can be rolled back.
	Template        string `json:"template"`
	TemplateVersion int    `json:"template_version"`
	// PHPVersion is the PHP a php site runs. The runtime itself is
	// installed in S4; S2 renders the configuration that talks to it.
	PHPVersion string `json:"php_version,omitempty"`
	// Upstream is the address a proxy site forwards to: host:port, unix:/path,
	// or an http(s)://host[:port][/path] URL. Query strings, fragments and
	// userinfo are refused.
	Upstream string `json:"upstream,omitempty"`
	// TLS says the site has a certificate and renders the HTTPS server
	// block. The certificate bytes live outside the row; this flag only says
	// whether the current configuration uses them.
	TLS bool `json:"tls,omitempty"`
	// ForceHTTPS makes the HTTP block redirect everything except the ACME
	// challenge to HTTPS.
	ForceHTTPS bool `json:"force_https,omitempty"`
	// HSTS is the HTTP Strict-Transport-Security switch. It is off unless
	// the operator explicitly turns it on.
	HSTS bool `json:"hsts,omitempty"`
	// ConfigPath is derived, never stored: <conf dir>/<id>.conf.
	ConfigPath string `json:"config_path,omitempty"`
	// View fields, filled from `nginx -T`:
	InNginx    bool      `json:"in_nginx"`
	NginxFile  string    `json:"nginx_file,omitempty"`
	NginxState string    `json:"nginx_state,omitempty"` // managed | unmanaged | missing
	Conflict   string    `json:"conflict,omitempty"`
	Probe      *Probe    `json:"probe,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// Probe is one HTTP check against localhost with the site's Host header.
type Probe struct {
	Status int    `json:"status"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
	TookMS int64  `json:"took_ms"`
}

// Validation errors carry a stable code so the API answers one shape.
type Error struct {
	CodeName string
	Msg      string
}

// Error is the message alone. The code travels in Code(): the API sends them as
// two fields, and a message that repeats its own code reads as a stutter in the
// form ("include_conflict: include_conflict: ...").
func (e *Error) Error() string { return e.Msg }

// Code implements the invoke error interface.
func (e *Error) Code() string { return e.CodeName }

// Validation constants. They are also the agent's: a rendered config is only
// accepted for a root under one of these trees.
var (
	ErrInvalid = errors.New("invalid site")
)

var (
	domainPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
	rootPattern   = regexp.MustCompile(`^/[A-Za-z0-9._/-]*$`)
)

// Defaults are what the panel chooses for a new site. WebRoot is a package
// default; the agent re-checks the root against its own configured tree.
const (
	DefaultPort      = 80
	MaxDomains       = 16
	DefaultCategory  = "默认分类"
	MaxCategoryRunes = 64
)

// WebRoot and LogDir come from internal/paths, which is the only place that
// knows where the root lives.
//
// They are functions, not variables: the root is pinned at startup (--root), and
// a value computed at package init would answer with the deployment default
// instead of the one this process is running against.

// DefaultWebRoot is the tree a new site's root goes under.
func DefaultWebRoot() string { return paths.WWW() }

// DefaultLogDir is where a site's access/error logs go. The agent creates it
// before the first -t: nginx opens its log files while testing the config, so a
// missing directory fails the test, not the first request.
func DefaultLogDir() string { return paths.SiteLogs() }

// Normalize validates a site and fills the defaults. webRoot may be empty, in
// which case the panel's web root is assumed.
func Normalize(s Site, webRoot string) (Site, error) {
	if webRoot == "" {
		webRoot = paths.WWW()
	}
	s.ID = strings.TrimSpace(strings.ToLower(s.ID))
	s.Name = strings.TrimSpace(s.Name)
	category, err := normalizeCategory(s.Category)
	if err != nil {
		return Site{}, err
	}
	s.Category = category
	s.Root = strings.TrimSpace(s.Root)
	if s.ID == "" {
		return Site{}, invalid("id_required", "id is required")
	}
	if !ValidSiteID(s.ID) {
		return Site{}, invalid("id_invalid",
			"id must be a lowercase domain or name (letters, digits, dots or hyphens, max 253)")
	}
	if s.Name == "" {
		s.Name = s.ID
	}
	domains, err := normalizeDomains(s.Domains)
	if err != nil {
		return Site{}, err
	}
	s.Domains = domains
	switch s.Runtime {
	case "":
		s.Runtime = RuntimeStatic
	case RuntimeStatic, RuntimePHP, RuntimeProxy:
	default:
		return Site{}, invalid("runtime_invalid", "runtime must be static, php or proxy")
	}
	if err := normalizeTemplate(&s); err != nil {
		return Site{}, err
	}
	if err := checkRuntimeConfig(&s); err != nil {
		return Site{}, err
	}
	if err := checkSiteShape(&s); err != nil {
		return Site{}, err
	}
	if s.Listen == 0 {
		s.Listen = DefaultPort
	}
	if s.Listen != DefaultPort {
		return Site{}, invalid("listen_not_supported_in_s1", "S1 renders port 80 only")
	}
	root, err := normalizeRoot(s.Root, webRoot, s.ID)
	if err != nil {
		return Site{}, err
	}
	s.Root = root
	return s, nil
}

// normalizeCategory keeps the operator's label while bounding what the panel
// will store and return. An empty label is meaningful as "not chosen yet", so
// it becomes the default instead of an empty cell in the list.
func normalizeCategory(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return DefaultCategory, nil
	}
	if !utf8.ValidString(raw) || utf8.RuneCountInString(raw) > MaxCategoryRunes ||
		strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return "", invalid("category_invalid",
			fmt.Sprintf("category must be at most %d characters and contain no control characters", MaxCategoryRunes))
	}
	return raw, nil
}

// The template follows the runtime: a static site is rendered by the static
// template, a PHP site by the PHP one. The template version is the current
// one for that template, and the template's own version - not the site's - is
// what changes when the template does.
func normalizeTemplate(s *Site) error {
	if s.Template == "" {
		s.Template = string(s.Runtime)
	}
	if s.TemplateVersion == 0 {
		v, err := CurrentVersion(s.Template)
		if err != nil {
			return err
		}
		s.TemplateVersion = v
	}
	return nil
}

func checkSiteShape(s *Site) error {
	if s.TLS && s.TemplateVersion < 2 {
		return invalid("template_version_invalid", "a TLS site needs template version 2")
	}
	if s.ForceHTTPS && !s.TLS {
		return invalid("tls_required", "force HTTPS needs a TLS certificate")
	}
	if s.HSTS && !s.TLS {
		return invalid("tls_required", "HSTS needs a TLS certificate")
	}
	return nil
}

// normalizeDomains lowercases, de-duplicates and validates the hostname list.
// ASCII only in S1: an IDN needs punycode conversion, and doing it halfway is
// worse than saying so.
func normalizeDomains(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, invalid("domain_required", "at least one domain is required")
	}
	if len(in) > MaxDomains {
		return nil, invalid("domain_too_many", fmt.Sprintf("at most %d domains per site", MaxDomains))
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, d := range in {
		d = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(d)), ".")
		if d == "" {
			return nil, invalid("domain_invalid", "a domain is empty")
		}
		if len(d) > 253 || !validDomainOrIP(d) {
			return nil, invalid("domain_invalid",
				fmt.Sprintf("%q is not a hostname or IPv4 address (ASCII only)", d))
		}
		if seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	return out, nil
}

// normalizeRoot fills and validates the web root: an absolute path under the
// web root, never the web root itself, never with a way back out.
func normalizeRoot(raw, webRoot, id string) (string, error) {
	if raw == "" {
		raw = strings.TrimSuffix(webRoot, "/") + "/" + id
	}
	if !rootPattern.MatchString(raw) {
		return "", invalid("root_invalid", "root must be an absolute path without spaces or metacharacters")
	}
	if strings.Contains(raw, "..") {
		return "", invalid("root_invalid", "root must not contain ..")
	}
	clean := strings.TrimSuffix(rootPattern.FindString(raw), "/")
	if clean == "" || clean == "/" {
		return "", invalid("root_invalid", "root must name a directory")
	}
	if !under(clean, webRoot) {
		return "", invalid("root_outside_web_root",
			fmt.Sprintf("root must be under %s", webRoot))
	}
	if clean == strings.TrimSuffix(webRoot, "/") {
		return "", invalid("root_invalid", "root must be below the web root, not the web root itself")
	}
	return clean, nil
}

func under(path, root string) bool {
	root = strings.TrimSuffix(root, "/")
	return path == root || strings.HasPrefix(path, root+"/")
}

func invalid(code, msg string) error {
	return &Error{CodeName: code, Msg: msg}
}

// Render returns the site's nginx config. The header is part of the contract:
// a human who opens the file must know that the next save overwrites it.
//
// logDir is where the access and error logs go; "" uses the panel's own site
// log directory. The panel and the agent must be told the same directory
// (site.log_dir), which is why the argument is explicit rather than read from a
// package variable.
//
// The rendering itself is the template's job. This function keeps S1's
// signature and S1's bytes - the static template renders exactly what this
// used to render, and a test compares the two - and picks the template the
// site's runtime asks for.
func Render(s Site, logDir string) (string, error) {
	if len(s.Domains) == 0 {
		return "", invalid("domain_required", "cannot render a site without a domain")
	}
	tplID := s.Template
	if tplID == "" {
		tplID = string(s.Runtime)
	}
	if tplID == "" {
		tplID = TemplateStatic
	}
	tpl, err := Lookup(tplID, s.TemplateVersion)
	if err != nil {
		return "", err
	}
	conf, _, err := RenderTemplate(tpl, TemplateDataFor(s, logDir))
	if err != nil {
		return "", err
	}
	return conf, nil
}

// ConfigFileName is the one file a site owns.
func ConfigFileName(id string) string { return id + ".conf" }

// DecodeDomains reads the JSON column.
func DecodeDomains(raw string) ([]string, error) {
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// EncodeDomains writes the JSON column.
func EncodeDomains(d []string) string {
	raw, _ := json.Marshal(d)
	return string(raw)
}

// ServerBlock is one `server { }` found in `nginx -T`.
type ServerBlock struct {
	File        string
	ServerNames []string
	Root        string
	Listen      string
}

// PrimaryDomain is the first server_name, or "".
func (b ServerBlock) PrimaryDomain() string {
	if len(b.ServerNames) == 0 {
		return ""
	}
	return b.ServerNames[0]
}

// ListensOn reports whether the block listens on the given port.
func (b ServerBlock) ListensOn(port int) bool {
	ls := b.Listen
	if ls == "" {
		return port == 80
	}
	host, p, err := net.SplitHostPort(ls)
	_ = host
	if err != nil {
		// "80" or "80 default_server"
		fields := strings.Fields(ls)
		if len(fields) > 0 {
			return fields[0] == fmt.Sprint(port)
		}
		return false
	}
	return p == fmt.Sprint(port)
}
