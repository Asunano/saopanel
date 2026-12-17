package index

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

func parseSource(c Config) sourceConfig {
	out := sourceConfig{
		source:     strings.TrimSpace(c.URL),
		cacheDir:   strings.TrimSpace(c.CacheDir),
		mirrors:    c.Mirrors,
		mirrorMode: c.MirrorMode,
	}
	rawURL, rawKey := strings.TrimSpace(c.URL), strings.TrimSpace(c.PublicKey)
	switch {
	case rawURL == "" && rawKey == "":
		return out
	case rawURL == "" || rawKey == "":
		out.err = coded(CodeConfigInvalid,
			"set both "+EnvURL+" and "+EnvPublicKey, nil)
		return out
	case out.cacheDir == "":
		out.err = coded(CodeConfigInvalid, "appstore cache directory is not configured", nil)
		return out
	}
	u, err := parseIndexURL(rawURL)
	if err != nil {
		out.err = coded(CodeConfigInvalid, "invalid application index URL", err)
		return out
	}
	key, err := decodePublicKey(rawKey)
	if err != nil {
		out.err = coded(CodeConfigInvalid, "invalid Ed25519 public key", err)
		return out
	}
	out.url, out.key, out.source = u, key, u.String()
	return out
}

func (c sourceConfig) configured() bool {
	return c.err == nil && c.url != nil && len(c.key) == ed25519.PublicKeySize
}

func initialStatus(c sourceConfig) Status {
	switch {
	case c.err != nil:
		return Status{
			Mode: "unconfigured", Source: c.source,
			LastError: c.err.Error(), LastErrorCode: c.err.ErrCode,
		}
	case !c.configured():
		return Status{Mode: "local", Source: "local"}
	default:
		return Status{Configured: true, Mode: "local", Source: c.source}
	}
}

func parseIndexURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if err := validateFetchURL(u); err != nil {
		return nil, err
	}
	if path.Base(u.Path) != FileName {
		return nil, errors.New("URL path must end in /" + FileName)
	}
	u.Fragment = ""
	return u, nil
}

// validateFetchURL accepts HTTPS, plus HTTP only for a loopback test server.
// A production source that is plain HTTP is refused even if it points at a
// syntactically valid host.
func validateFetchURL(u *url.URL) error {
	if u == nil || !u.IsAbs() || u.Host == "" {
		return errors.New("URL must be absolute")
	}
	if u.User != nil {
		return errors.New("URL must not carry user information")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		if isLoopback(u.Hostname()) {
			return nil
		}
		return errors.New("plain HTTP is only accepted for loopback test sources")
	default:
		return errors.New("only HTTPS URLs are accepted")
	}
}

func isLoopback(host string) bool {
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func decodePublicKey(raw string) (ed25519.PublicKey, error) {
	raw = strings.TrimSpace(raw)
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		b, err = base64.RawStdEncoding.DecodeString(raw)
	}
	if err != nil {
		return nil, errors.New("public key is not base64")
	}
	if len(b) != ed25519.PublicKeySize {
		return nil, errors.New("public key must be 32 bytes")
	}
	return ed25519.PublicKey(append([]byte(nil), b...)), nil
}

func defaultClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 4 {
				return errors.New("too many redirects")
			}
			if len(via) > 0 && via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
				return errors.New("an HTTPS source cannot redirect to plain HTTP")
			}
			return validateFetchURL(req.URL)
		},
	}
}

func signatureURL(u *url.URL) *url.URL {
	out := *u
	out.Path += ".sig"
	out.RawPath = ""
	out.Fragment = ""
	return &out
}
