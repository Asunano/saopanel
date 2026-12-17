// Package mirror selects GitHub download origins for the panel and agents.
//
// A deployment can prefer a direct GitHub connection, go straight to one of
// the HubProxy-style mirrors, or stay in the default auto mode: try GitHub
// first and fall back to the mirrors when the direct attempt does not answer
// in time. Mirrors take the shape prefix + full GitHub URL (for example
// https://mirror-axis.drxian.qzz.io/https://github.com/...).
package mirror

import (
	"fmt"
	"net/url"
	"strings"
)

// Mode values and the default used when the setting is absent.
const (
	ModeAuto    = "auto"
	ModeDirect  = "direct"
	ModeMirror  = "mirror"
	DefaultMode = ModeAuto
)

// OfficialMirrors are the ordered mirror prefixes this build understands.
var OfficialMirrors = []string{
	"https://mirror-axis.drxian.qzz.io/",
	"https://v4.gh-proxy.org/",
}

// OfficialMirrorsList returns a copy of OfficialMirrors for API responses.
func OfficialMirrorsList() []string {
	return append([]string(nil), OfficialMirrors...)
}

// NormalizeMode trims and validates a mirror mode. An empty value means auto.
func NormalizeMode(raw string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode == "" {
		return DefaultMode, nil
	}
	switch mode {
	case ModeAuto, ModeDirect, ModeMirror:
		return mode, nil
	default:
		return "", fmt.Errorf("mirror mode must be auto, direct or mirror")
	}
}

// ModeOrDefault returns the normalized mode, falling back to auto on input
// that should already have been rejected at the configuration boundary.
func ModeOrDefault(raw string) string {
	mode, err := NormalizeMode(raw)
	if err != nil {
		return DefaultMode
	}
	return mode
}

// IsGitHubURL reports whether raw points at a GitHub-controlled host that a
// HubProxy prefix can accelerate. Mirror URLs themselves are not rewritten.
func IsGitHubURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "github.com", "www.github.com", "api.github.com",
		"raw.githubusercontent.com", "objects.githubusercontent.com",
		"codeload.github.com":
		return true
	}
	return strings.HasSuffix(host, ".githubusercontent.com")
}

// MirrorURL builds the HubProxy URL for raw: prefix + full original URL.
func MirrorURL(prefix, raw string) string {
	return strings.TrimRight(strings.TrimSpace(prefix), "/") + "/" + strings.TrimSpace(raw)
}

// Candidate is one origin to try for a resource.
type Candidate struct {
	URL    string
	Mirror bool
}

// Candidates returns the ordered origins for raw under mode. Non-GitHub URLs
// cannot be accelerated by a GitHub mirror, so they only yield the original
// URL. Mirrors are the prefixes in order; empty entries are ignored.
func Candidates(raw, mode string, mirrors []string) []Candidate {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	norm, err := NormalizeMode(mode)
	if err != nil {
		norm = DefaultMode
	}
	if !IsGitHubURL(raw) {
		return []Candidate{{URL: raw}}
	}
	out := make([]Candidate, 0, len(mirrors)+1)
	seen := map[string]bool{}
	add := func(u string, isMirror bool) {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] {
			return
		}
		seen[u] = true
		out = append(out, Candidate{URL: u, Mirror: isMirror})
	}
	if norm == ModeAuto || norm == ModeDirect {
		add(raw, false)
	}
	if norm == ModeAuto || norm == ModeMirror {
		for _, prefix := range mirrors {
			if strings.TrimSpace(prefix) == "" {
				continue
			}
			add(MirrorURL(prefix, raw), true)
		}
	}
	return out
}

// CandidatesDefault uses OfficialMirrors.
func CandidatesDefault(raw, mode string) []Candidate {
	return Candidates(raw, mode, OfficialMirrors)
}
