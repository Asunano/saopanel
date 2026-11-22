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
	return TemplateDataForPorts(s, logDir, DefaultPort, 443, "/var/lib/saopanel/acme")
}

// TemplateDataForPorts is TemplateDataFor with the deployment's HTTP/TLS
// ports and challenge root. Production leaves the defaults; the test panel
// injects its isolated ports here, never into the site row.
func TemplateDataForPorts(s Site, logDir string, httpPort, tlsPort int, challengeRoot string) TemplateData {
	return TemplateDataForDeployment(s, logDir, httpPort, tlsPort, challengeRoot, DefaultCertDir)
}

// DefaultCertDir is where issued certificates live on the node.
const DefaultCertDir = "/var/lib/saopanel/certs"

// TemplateDataForDeployment is the full form: ports, challenge root and
// certificate root. The test panel overrides all three; production leaves
// them at the defaults.
func TemplateDataForDeployment(s Site, logDir string, httpPort, tlsPort int, challengeRoot, certRoot string) TemplateData {
	if logDir == "" {
		logDir = DefaultLogDir
	}
	if httpPort == 0 {
		httpPort = DefaultPort
	}
	if tlsPort == 0 {
		tlsPort = 443
	}
	if challengeRoot == "" {
		challengeRoot = "/var/lib/saopanel/acme"
	}
	if certRoot == "" {
		certRoot = DefaultCertDir
	}
	domain := ""
	if len(s.Domains) > 0 {
		domain = s.Domains[0]
	}
	certDir := strings.TrimSuffix(certRoot, "/") + "/" + domain
	return TemplateData{
		ID:            s.ID,
		Domains:       s.Domains,
		Root:          s.Root,
		Listen:        s.Listen,
		HTTPListen:    httpPort,
		TLSListen:     tlsPort,
		LogBase:       strings.TrimSuffix(logDir, "/") + "/" + s.ID,
		PHPVersion:    s.PHPVersion,
		PHPSocket:     PHPSocketForOrEmpty(s.PHPVersion),
		Upstream:      s.Upstream,
		TLS:           s.TLS,
		ForceHTTPS:    s.ForceHTTPS,
		HSTS:          s.HSTS,
		CertPath:      certDir + "/fullchain.pem",
		KeyPath:       certDir + "/privkey.pem",
		ChallengeRoot: challengeRoot,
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
