package index

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"saopanel/internal/core/mirror"
)

// fetchResult keeps the response URL (for redirect safety) separate from the
// canonical base used to resolve sibling resources. A mirror-served index must
// resolve its signature and manifests against the original GitHub URL so each
// one still tries every mirror candidate.
type fetchResult struct {
	body  []byte
	final *url.URL
	base  *url.URL
}

func (m *Manager) fetchIndex(ctx context.Context) (Index, []byte, []byte, *url.URL, error) {
	res, err := m.fetchDetailed(ctx, m.cfg.url, MaxIndexBytes, CodeDownloadFailed,
		"index download failed")
	if err != nil {
		return Index{}, nil, nil, nil, err
	}
	if err := validateIndexURL(res.final); err != nil {
		return Index{}, nil, nil, nil, coded(CodeDownloadFailed,
			"index redirect left the index.json path", err)
	}
	if err := validateIndexURL(res.base); err != nil {
		return Index{}, nil, nil, nil, coded(CodeDownloadFailed,
			"index redirect left the index.json path", err)
	}
	sigURL := signatureURL(res.base)
	sig, _, err := m.fetch(ctx, sigURL, MaxSignatureBytes, CodeDownloadFailed,
		"index signature download failed")
	if err != nil {
		return Index{}, nil, nil, nil, err
	}
	if err := verifySignature(m.cfg.key, res.body, sig); err != nil {
		return Index{}, nil, nil, nil, coded(CodeSignatureInvalid,
			"index signature verification failed", err)
	}
	idx, err := parseIndex(res.body)
	if err != nil {
		return Index{}, nil, nil, nil, coded(CodeIndexInvalid, "index document is invalid", err)
	}
	return idx, res.body, sig, res.base, nil
}

func (m *Manager) fetch(ctx context.Context, u *url.URL, max int64, code, what string) ([]byte, *url.URL, error) {
	res, err := m.fetchDetailed(ctx, u, max, code, what)
	if err != nil {
		return nil, nil, err
	}
	return res.body, res.base, nil
}

func (m *Manager) fetchDetailed(ctx context.Context, u *url.URL, max int64, code, what string) (fetchResult, error) {
	if err := validateFetchURL(u); err != nil {
		return fetchResult{}, coded(code, what, err)
	}
	client, rec := mirrorClient(m.client)
	body, used, err := mirror.FetchBytes(ctx, client, u.String(), m.mirrorMode(), max,
		mirror.Options{
			Mirrors: m.cfg.mirrors,
			Headers: map[string]string{
				"Accept":     "application/json, application/octet-stream;q=0.9",
				"User-Agent": "saopanel-appstore/1",
			},
		})
	if err != nil {
		return fetchResult{}, coded(code, what, err)
	}
	final := rec.finalURL()
	if final == nil {
		parsed, parseErr := url.Parse(used)
		if parseErr != nil {
			return fetchResult{}, coded(code, what, parseErr)
		}
		final = parsed
	}
	if err := validateFetchURL(final); err != nil {
		return fetchResult{}, coded(code, what, err)
	}
	return fetchResult{body: body, final: final, base: canonicalBase(u, used, final)}, nil
}

func (m *Manager) mirrorMode() string {
	if m.cfg.mirrorMode == nil {
		return mirror.DefaultMode
	}
	return mirror.ModeOrDefault(m.cfg.mirrorMode())
}

// canonicalBase avoids pinning the base URL to a mirror host: when a mirror
// candidate served the index, relative signature and manifest requests must be
// built from the original GitHub URL so fallback can still try every mirror.
func canonicalBase(raw *url.URL, used string, final *url.URL) *url.URL {
	if used == raw.String() {
		return final
	}
	if mirror.IsGitHubURL(final.String()) {
		return final
	}
	return raw
}

// mirrorClientRecorder remembers the last request URL that produced an HTTP
// response, so redirect validation still sees the real final URL even though
// mirror.FetchBytes only returns the winning candidate.
type mirrorClientRecorder struct {
	base http.RoundTripper
	mu   sync.Mutex
	url  *url.URL
}

func (r *mirrorClientRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := r.base.RoundTrip(req)
	if err == nil && resp != nil {
		r.mu.Lock()
		r.url = req.URL
		r.mu.Unlock()
	}
	return resp, err
}

func (r *mirrorClientRecorder) finalURL() *url.URL {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.url
}

func mirrorClient(client *http.Client) (*http.Client, *mirrorClientRecorder) {
	if client == nil {
		client = http.DefaultClient
	}
	rec := &mirrorClientRecorder{base: client.Transport}
	if rec.base == nil {
		rec.base = http.DefaultTransport
	}
	cloned := *client
	cloned.Transport = rec
	return &cloned, rec
}

func readLimited(r io.Reader, max int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, errors.New("response is larger than the configured limit")
	}
	return b, nil
}

func verifySignature(key ed25519.PublicKey, doc, signature []byte) error {
	if len(key) != ed25519.PublicKeySize {
		return errors.New("public key is not 32 bytes")
	}
	raw := strings.TrimSpace(string(signature))
	sig, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		sig, err = base64.RawStdEncoding.DecodeString(raw)
	}
	if err != nil {
		return errors.New("signature is not base64")
	}
	if len(sig) != ed25519.SignatureSize {
		return errors.New("signature is not 64 bytes")
	}
	if !ed25519.Verify(key, doc, sig) {
		return errors.New("signature does not match the index bytes")
	}
	return nil
}

func validateIndexURL(u *url.URL) error {
	if err := validateFetchURL(u); err != nil {
		return err
	}
	if u == nil || pathBase(u.Path) != FileName {
		return errors.New("URL path must end in /" + FileName)
	}
	return nil
}
