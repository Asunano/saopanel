// Package endpoint validates the base URL of an OpenAI-compatible provider.
// It is deliberately free of syscalls and database code so the rule can be
// tested on Windows as well as Linux; both the HTTP layer and provider.Save
// call it, and neither may drift to a laxer copy.
package endpoint

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// ErrInvalid is returned for every rejected URL. Callers map it to the
// provider_base_url_invalid wire code; the text is operator-facing.
var ErrInvalid = errors.New("base_url 只填到 /v1，不要带 /chat/completions")

// NormalizeBaseURL validates raw and returns the canonical form: no trailing
// slash, no userinfo, query or fragment, and the last path segment must be
// exactly "v1". /v1, /v1/ and /api/v1 are accepted; a bare host, /v1beta,
// /v2 and /v1/chat/completions are not.
func NormalizeBaseURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ErrInvalid
	}
	// Check the raw text before url.Parse: it keeps a trailing "?" as
	// ForceQuery, and it normalizes "./" and "../" silently in some forms. The
	// browser and the server must reject the same input, so this check is on the
	// characters the operator actually typed.
	if strings.ContainsAny(s, "?#\\") || strings.ContainsAny(s, " \t\r\n") {
		return "", ErrInvalid
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", ErrInvalid
	}
	if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return "", ErrInvalid
	}
	if u.Host == "" || u.Opaque != "" {
		return "", ErrInvalid
	}
	if u.User != nil {
		return "", ErrInvalid
	}
	if u.RawQuery != "" || u.ForceQuery {
		return "", ErrInvalid
	}
	if u.Fragment != "" {
		return "", ErrInvalid
	}
	if strings.Contains(u.Path, `\`) {
		return "", ErrInvalid
	}
	segments, err := pathSegments(u)
	if err != nil {
		return "", err
	}
	// Rebuild instead of slicing s: the scheme and host are normalized, and no
	// userinfo/query/fragment can survive into the stored value.
	out := strings.ToLower(u.Scheme) + "://" + u.Host + "/" + strings.Join(segments, "/")
	if _, err := url.Parse(out); err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return out, nil
}

// pathSegments validates the escaped path and returns the raw segments. It uses
// EscapedPath so an encoded slash or dot stays visible: url.Parse would decode
// %2f and %2e into a path that looks harmless.
func pathSegments(u *url.URL) ([]string, error) {
	path := u.EscapedPath()
	if path == "" || !strings.HasPrefix(path, "/") {
		return nil, ErrInvalid
	}
	trimmed := strings.TrimPrefix(path, "/")
	trimmed = strings.TrimSuffix(trimmed, "/")
	if trimmed == "" || strings.HasPrefix(trimmed, "/") {
		return nil, ErrInvalid
	}
	segments := strings.Split(trimmed, "/")
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return nil, ErrInvalid
		}
		decoded, err := url.PathUnescape(seg)
		if err != nil || decoded == "" || decoded == "." || decoded == ".." ||
			strings.ContainsAny(decoded, `/\`) {
			return nil, ErrInvalid
		}
	}
	if segments[len(segments)-1] != "v1" {
		return nil, ErrInvalid
	}
	return segments, nil
}
