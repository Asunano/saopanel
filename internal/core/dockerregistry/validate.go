package dockerregistry

// Registry URL validation. A registry is a host and an optional port, never a
// path: Docker's image reference grammar has no room for one, and accepting a
// path here would let a user believe `registry.example.com/team` scopes a
// credential when it does not.

import (
	"net"
	"net/url"
	"strconv"
	"strings"
)

const maxURLLength = 255

// NormalizeURL canonicalizes a registry address. The scheme is accepted for
// convenience (https://reg.example.com) and stripped; http:// sets insecure so
// the page can warn that the credential travels in clear text to that host.
func NormalizeURL(raw string) (canonical string, insecure bool, err error) {
	value := strings.TrimSpace(raw)
	if value == "" || len(value) > maxURLLength {
		return "", false, ErrInvalidURL
	}
	if strings.ContainsAny(value, " \t\r\n?#@") {
		return "", false, ErrInvalidURL
	}
	lower := strings.ToLower(value)
	switch {
	case strings.HasPrefix(lower, "https://"):
		value = value[len("https://"):]
	case strings.HasPrefix(lower, "http://"):
		value = value[len("http://"):]
		insecure = true
	}
	value = strings.TrimSuffix(value, "/")
	if value == "" || strings.ContainsAny(value, "/\\") {
		return "", false, ErrInvalidURL
	}
	host, port, splitErr := net.SplitHostPort(value)
	if splitErr != nil {
		if strings.Contains(value, ":") {
			return "", false, ErrInvalidURL
		}
		host = value
	} else {
		n, convErr := strconv.Atoi(port)
		if convErr != nil || n < 1 || n > 65535 {
			return "", false, ErrInvalidURL
		}
		value = net.JoinHostPort(host, port)
	}
	if host == "" || strings.ContainsAny(host, ":") {
		return "", false, ErrInvalidURL
	}
	// Docker resolves a reference whose first component has no dot and no port
	// against Docker Hub (localhost excepted), so such a row could only ever
	// receive credentials meant for Hub.
	if port == "" && !strings.Contains(host, ".") && strings.ToLower(host) != "localhost" {
		return "", false, ErrInvalidURL
	}
	if u, parseErr := url.Parse("//" + host); parseErr != nil || u.Hostname() == "" {
		return "", false, ErrInvalidURL
	}
	canonical = strings.ToLower(value)
	return canonical, insecure, nil
}

// hostOf is the canonical registry host a registry address names. Docker
// Hub's two spellings normalize to one key so the builtin row matches both.
// It never guesses: an address without a dot or a port is that address.
func hostOf(imageOrURL string) string {
	value := strings.TrimSpace(strings.ToLower(imageOrURL))
	for _, prefix := range []string{"https://", "http://"} {
		if strings.HasPrefix(value, prefix) {
			value = strings.TrimPrefix(value, prefix)
			break
		}
	}
	host := strings.SplitN(value, "/", 2)[0]
	switch host {
	case "index.docker.io", "registry-1.docker.io", "docker.io":
		return "docker.io"
	}
	return host
}

// RegistryHostOf exposes the registry address normalization to the panel BFF.
func RegistryHostOf(imageOrURL string) string { return hostOf(imageOrURL) }

// ReferenceHostOf is the registry an image reference resolves to, by Docker's
// own rule: a reference without a slash, or whose first component has no dot
// and no colon and is not localhost, is a Docker Hub name (`myuser/app:1.0`,
// `app:1.0`). Everything else names its registry in the first component.
func ReferenceHostOf(reference string) string {
	value := strings.TrimSpace(strings.ToLower(reference))
	for _, prefix := range []string{"https://", "http://"} {
		if strings.HasPrefix(value, prefix) {
			// Not a reference spelling; an address keeps its own host.
			return hostOf(value)
		}
	}
	first := strings.SplitN(value, "/", 2)[0]
	if !strings.Contains(value, "/") ||
		(!strings.Contains(first, ".") && !strings.Contains(first, ":") && first != "localhost") {
		return "docker.io"
	}
	return hostOf(value)
}
