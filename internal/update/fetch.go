package update

// Transport for versions.json and its detached signature. The request carries
// only the running version, architecture and channel — no host id, token,
// cookie or install id (06 §5.1 privacy line).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxFeedBytes = 1 << 20

func (s *Service) fetchManifest(ctx context.Context, st Settings) (*Manifest, error) {
	manifestURL, sigURL, err := feedURLs(st, s.opts.CurrentVersion, s.opts.Arch)
	if err != nil {
		return nil, err
	}
	pub, err := ParsePublicKey(st.PubKey)
	if err != nil {
		return nil, err
	}
	data, err := s.fetch(ctx, manifestURL)
	if err != nil {
		return nil, fmt.Errorf("versions.json: %w", err)
	}
	sig, err := s.fetch(ctx, sigURL)
	if err != nil {
		return nil, fmt.Errorf("versions.json.sig: %w", err)
	}
	if err := VerifyDetached(pub, data, string(sig)); err != nil {
		return nil, err
	}
	var m Manifest
	if err := decodeJSON(data, &m); err != nil {
		return nil, fmt.Errorf("versions.json: %w", err)
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

func feedURLs(st Settings, current, arch string) (string, string, error) {
	base := strings.TrimSpace(st.url())
	if base == "" {
		return "", "", ErrNoURL
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return "", "", fmt.Errorf("update.url is invalid")
	}
	if err := safeFeedURL(u); err != nil {
		return "", "", err
	}
	q := url.Values{}
	q.Set("version", strings.TrimSpace(current))
	q.Set("arch", strings.TrimSpace(arch))
	q.Set("channel", st.Channel)
	u.RawQuery = q.Encode()
	u.Fragment = ""

	sig := *u
	sig.Path += ".sig"
	sig.RawQuery = ""
	return u.String(), sig.String(), nil
}

func safeFeedURL(u *url.URL) error {
	if u.User != nil {
		return fmt.Errorf("update.url must not contain credentials")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		host := u.Hostname()
		if host == "localhost" {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
	}
	return fmt.Errorf("update.url must use https (http is allowed only for loopback tests)")
}

func decodeJSON(data []byte, dst any) error {
	if err := json.Unmarshal(data, dst); err != nil {
		return err
	}
	return nil
}

func (s *Service) fetch(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "saopanel-update/"+versionForUA(s.opts.CurrentVersion))

	resp, err := s.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFeedBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxFeedBytes {
		return nil, fmt.Errorf("response is larger than %d bytes", maxFeedBytes)
	}
	if len(body) == 0 {
		return nil, fmt.Errorf("empty response")
	}
	return body, nil
}

func versionForUA(v string) string {
	if strings.TrimSpace(v) == "" {
		return "unknown"
	}
	return strings.TrimSpace(v)
}

func (s *Service) client() *http.Client {
	base := s.opts.Client
	if base == nil {
		base = &http.Client{Timeout: 15 * time.Second}
	}
	c := *base
	if c.Timeout <= 0 {
		c.Timeout = 15 * time.Second
	}
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return errors.New("too many redirects")
		}
		return safeFeedURL(req.URL)
	}
	return &c
}
