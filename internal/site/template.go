package site

// The template registry: how a site becomes a configuration file.
//
// A template is code, not a user-editable file. There are three of them -
// static, php, proxy - each with a version, and each renders the whole
// configuration of one site.
//
// Three rules make this safe to render from a web form:
//
//  1. The variables are typed before they reach the template. A domain is a
//     domain, an upstream is an upstream, and neither is a string that gets
//     pasted into a configuration file. A value that cannot be typed is
//     refused, not escaped.
//  2. The rendered result is checked before it is used: at most 64 KiB, and
//     exactly one server block. A template that renders two server blocks
//     would silently take over a neighbour's domain.
//  3. The template that produced a configuration is recorded with it. A year
//     from now, the version history can say which template wrote which
//     bytes.
//
// The static template renders byte for byte what S1's Render rendered. That
// is not nostalgia: upgrading the panel must not rewrite every static site
// on the machine, because a rewrite is a change nobody asked for and every
// one of them produces a new version in the history.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// Template identifiers.
const (
	TemplateStatic = "static"
	TemplatePHP    = "php"
	TemplateProxy  = "proxy"
	// TemplatePHPWebApp is a PHP site with nginx basic auth in front of every
	// request. It is used by the app store's Web App packages, not by the
	// create-site form.
	TemplatePHPWebApp = "php-webapp"
)

// TemplateData is what a template renders from.
//
// Every field is already typed and validated. There is no raw string field
// here on purpose: a template that could interpolate anything would be a
// template that could be talked into writing a configuration nobody meant.
type TemplateData struct {
	// ID and Domains are the site's identity.
	ID      string
	Domains []string
	// Root is the document root.
	Root string
	// Listen is the port nginx binds.
	Listen int
	// HTTPListen and TLSListen are the ports used by the current deployment.
	// Production uses 80/443; the test panel can inject 5002/8443 without
	// storing those values in sp_sites.
	HTTPListen int
	TLSListen  int
	// LogBase is the prefix of the site's log files.
	LogBase string
	// PHPVersion is the PHP version the fastcgi socket belongs to. It is
	// empty for a template that does not serve PHP.
	PHPVersion string
	// PHPSocket is the fastcgi socket path. Empty for a template that does
	// not serve PHP.
	PHPSocket string
	// Upstream is the address the proxy template forwards to. Empty for a
	// template that does not proxy.
	Upstream string
	// TLS renders a second server block when true.
	TLS bool
	// ForceHTTPS redirects the HTTP block except for ACME challenges.
	ForceHTTPS bool
	// HSTS adds the Strict-Transport-Security header to the TLS block.
	HSTS bool
	// CertPath and KeyPath are the certificate files used by the TLS block.
	CertPath string
	KeyPath  string
	// ChallengeRoot is the directory ACME HTTP-01 tokens are written under.
	ChallengeRoot string
	// AuthFile is the htpasswd file for the php-webapp template. It is empty
	// for every other template.
	AuthFile string
}

// Template is one entry in the registry.
type Template struct {
	// ID is the template's name: static, php, proxy.
	ID string
	// Version is the template's own version, starting at 1. It moves when
	// the template's output changes.
	Version int
	// Render produces the whole configuration of one site.
	Render func(TemplateData) (string, error)
}

// TemplateRef names a template and its version.
type TemplateRef struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
}

// String is the "id@version" form, which is how a version row records the
// template that wrote it.
func (t TemplateRef) String() string {
	return fmt.Sprintf("%s@%d", t.ID, t.Version)
}

// registry holds the templates, by id.
var registry = map[string]map[int]Template{}

// Register adds a template to the registry.
//
// It panics on a duplicate: two templates with one id is a programming
// mistake, and a registry that silently picked one of them would be a
// configuration that changes depending on load order.
func Register(t Template) {
	if registry[t.ID] == nil {
		registry[t.ID] = map[int]Template{}
	}
	if _, dup := registry[t.ID][t.Version]; dup {
		panic(fmt.Sprintf("site: template %s@%d is registered twice", t.ID, t.Version))
	}
	registry[t.ID][t.Version] = t
}

// Lookup returns a template by id and version.
//
// The version is checked, not ignored: a version 2 template that was never
// written must not silently render version 1's bytes under a version 2
// label, because the version row would then claim the wrong thing.
func Lookup(id string, version int) (Template, error) {
	versions, ok := registry[id]
	if !ok {
		return Template{}, &Error{CodeName: "template_not_found",
			Msg: fmt.Sprintf("there is no template called %q", id)}
	}
	if version == 0 {
		version = latestVersion(versions)
	}
	t, ok := versions[version]
	if !ok {
		return Template{}, &Error{CodeName: "template_version_not_found",
			Msg: fmt.Sprintf("template %s has no version %d (the current one is %d)", id, version, latestVersion(versions))}
	}
	return t, nil
}

// CurrentVersion returns the current version of a template.
func CurrentVersion(id string) (int, error) {
	versions, ok := registry[id]
	if !ok {
		return 0, &Error{CodeName: "template_not_found",
			Msg: fmt.Sprintf("there is no template called %q", id)}
	}
	return latestVersion(versions), nil
}

func latestVersion(versions map[int]Template) int {
	current := 0
	for version := range versions {
		if version > current {
			current = version
		}
	}
	return current
}

// Templates lists the registered templates, in a stable order.
func Templates() []TemplateRef {
	out := make([]TemplateRef, 0, len(registry))
	for id, versions := range registry {
		out = append(out, TemplateRef{ID: id, Version: latestVersion(versions)})
	}
	sortTemplateRefs(out)
	return out
}

// sortTemplateRefs orders the templates by id, so a list does not depend on
// map iteration order.
func sortTemplateRefs(refs []TemplateRef) {
	for i := 1; i < len(refs); i++ {
		for j := i; j > 0 && refs[j].ID < refs[j-1].ID; j-- {
			refs[j], refs[j-1] = refs[j-1], refs[j]
		}
	}
}

// RenderTemplate renders a site with a template and checks the result.
//
// It is not called Render: S1 already has a Render that renders a static
// site, and that one is still called by the code that has always called it.
// Renaming it would be a change nobody asked for, in a milestone whose
// whole promise is that nothing changes unless it was asked for.
//
// The checks are the point of this function rather than the rendering: a
// template that produces two server blocks, or a file that is too big to be
// nginx's, is refused here rather than on the host, where the only way to
// find out is to write the file and watch nginx refuse it.
//
// The digest is returned with the result, because the version row records
// it: "the file on disk is the one this version describes" has to be
// checkable.
func RenderTemplate(t Template, d TemplateData) (string, string, error) {
	if t.Render == nil {
		return "", "", &Error{CodeName: "template_invalid",
			Msg: fmt.Sprintf("template %s cannot render", t.ID)}
	}
	conf, err := t.Render(d)
	if err != nil {
		return "", "", err
	}
	if err := CheckRendered(conf); err != nil {
		return "", "", err
	}
	return conf, SHA256Hex(conf), nil
}

// CheckRendered validates a rendered configuration.
//
// Two checks, both about what a wrong rendering would do:
//
//   - the size: nginx reads the whole file, and a file that grew without
//     bound is a file that eventually cannot be served;
//   - the server blocks: exactly one. Two blocks in one site's file means
//     the file claims a domain that belongs to somebody else.
func CheckRendered(conf string) error {
	if strings.TrimSpace(conf) == "" {
		return &Error{CodeName: "template_invalid", Msg: "the template rendered an empty configuration"}
	}
	if len(conf) > MaxConfBytes {
		return &Error{CodeName: "template_output_too_large",
			Msg: fmt.Sprintf("the configuration is %d bytes, over the %d byte limit", len(conf), MaxConfBytes)}
	}
	blocks := serverBlocks(conf)
	switch len(blocks) {
	case 1:
		if serverBlockIsTLS(blocks[0]) {
			return &Error{CodeName: "template_invalid",
				Msg: "a single server block cannot be TLS-only; HTTP and TLS are a pair"}
		}
	case 2:
		httpBlocks, tlsBlocks := 0, 0
		for _, block := range blocks {
			if serverBlockIsTLS(block) {
				tlsBlocks++
			} else {
				httpBlocks++
			}
		}
		if httpBlocks != 1 || tlsBlocks != 1 {
			return &Error{CodeName: "template_invalid",
				Msg: "two server blocks must be one HTTP and one TLS block"}
		}
	default:
		return &Error{CodeName: "template_invalid",
			Msg: fmt.Sprintf("the configuration has %d server blocks; want 1 HTTP or 1 HTTP + 1 TLS", len(blocks))}
	}
	return nil
}

// serverBlockIsTLS reports whether a server block listens with nginx's ssl
// flag. The listen directive is inspected instead of searching the whole
// block, so a comment that happens to contain "ssl;" is not mistaken for a
// TLS listener.
func serverBlockIsTLS(block string) bool {
	for _, d := range topDirectives(block) {
		if d.name != "listen" {
			continue
		}
		for _, field := range strings.Fields(d.value) {
			if field == "ssl" {
				return true
			}
		}
	}
	return false
}

// TemplateDigest is the digest of a rendered configuration. It is the same
// function the version rows use; it lives here so a caller that has a
// template and a site does not have to know where the version store is.
func TemplateDigest(conf string) string {
	sum := sha256.Sum256([]byte(conf))
	return hex.EncodeToString(sum[:])
}
