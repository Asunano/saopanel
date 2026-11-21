package site

// The site's runtime settings: the values that belong to one kind of site
// rather than to every site.
//
// They live apart from the model because they are the model's answer to the
// templates, not the model's rules: what a php site needs is a PHP version,
// what a proxy site needs is an upstream, and the checks that decide whether
// those values are usable are the checks the templates make.

import (
	"strings"
)

// checkRuntimeConfig validates the settings that belong to a site's runtime.
//
// The static runtime has none. The php runtime needs a PHP version, and the
// proxy runtime needs an upstream - and both are checked here rather than in
// the template, because the check belongs to the model: the template refuses
// to render without them, but the answer to the operator ("this site has no
// upstream") belongs to the form that asked for one.
//
// The upstream is checked with the same rule the template uses. A value that
// would be refused at render time has to be refused at save time too, or the
// operator fills the form in again after a save that was always going to
// fail.
func checkRuntimeConfig(s *Site) error {
	switch s.Runtime {
	case RuntimeStatic:
		return nil
	case RuntimePHP:
		if s.PHPVersion == "" {
			return invalid("runtime_unavailable",
				"a php site needs a PHP version")
		}
		if _, err := PHPSocketFor(s.PHPVersion); err != nil {
			return err
		}
		return nil
	case RuntimeProxy:
		if s.Upstream == "" {
			return invalid("runtime_unavailable",
				"a proxy site needs an upstream")
		}
		_, err := NormalizeUpstream(s.Upstream)
		return err
	}
	return nil
}

// TemplateDataFor builds the data a template renders from.
//
// This is the one place that turns a site into template input, so it is the
// one place that has to be right: every value here was checked by
// Normalize, and nothing reaches a template that was not.
func TemplateDataFor(s Site, logDir string) TemplateData {
	if logDir == "" {
		logDir = DefaultLogDir
	}
	return TemplateData{
		ID:         s.ID,
		Domains:    s.Domains,
		Root:       s.Root,
		Listen:     s.Listen,
		LogBase:    strings.TrimSuffix(logDir, "/") + "/" + s.ID,
		PHPVersion: s.PHPVersion,
		PHPSocket:  PHPSocketForOrEmpty(s.PHPVersion),
		Upstream:   s.Upstream,
	}
}

// PHPSocketForOrEmpty is the socket of a PHP version, or "" when there is no
// version. The template decides what an empty socket means; this function
// only computes.
func PHPSocketForOrEmpty(version string) string {
	if version == "" {
		return ""
	}
	sock, err := PHPSocketFor(version)
	if err != nil {
		return ""
	}
	return sock
}
