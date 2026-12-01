package index

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func (m *Manager) fetchIndex(ctx context.Context) (Index, []byte, []byte, *url.URL, error) {
	raw, final, err := m.fetch(ctx, m.cfg.url, MaxIndexBytes, CodeDownloadFailed, "index download failed")
	if err != nil {
		return Index{}, nil, nil, nil, err
	}
	if err := validateIndexURL(final); err != nil {
		return Index{}, nil, nil, nil, coded(CodeDownloadFailed,
			"index redirect left the index.json path", err)
	}
	sigURL := signatureURL(final)
	sig, _, err := m.fetch(ctx, sigURL, MaxSignatureBytes, CodeDownloadFailed,
		"index signature download failed")
	if err != nil {
		return Index{}, nil, nil, nil, err
	}
	if err := verifySignature(m.cfg.key, raw, sig); err != nil {
		return Index{}, nil, nil, nil, coded(CodeSignatureInvalid,
			"index signature verification failed", err)
	}
	idx, err := parseIndex(raw)
	if err != nil {
		return Index{}, nil, nil, nil, coded(CodeIndexInvalid, "index document is invalid", err)
	}
	return idx, raw, sig, final, nil
}

func (m *Manager) fetch(ctx context.Context, u *url.URL, max int64, code, what string) ([]byte, *url.URL, error) {
	if err := validateFetchURL(u); err != nil {
		return nil, nil, coded(code, what, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, nil, coded(code, what, err)
	}
	req.Header.Set("Accept", "application/json, application/octet-stream;q=0.9")
	req.Header.Set("User-Agent", "saopanel-appstore/1")
	res, err := m.client.Do(req)
	if err != nil {
		return nil, nil, coded(code, what, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, nil, coded(code, what+" (HTTP "+strconv.Itoa(res.StatusCode)+")", nil)
	}
	if res.ContentLength > max {
		return nil, nil, coded(code, what+" (response exceeds the size limit)", nil)
	}
	body, err := readLimited(res.Body, max)
	if err != nil {
		return nil, nil, coded(code, what, err)
	}
	final := res.Request.URL
	if err := validateFetchURL(final); err != nil {
		return nil, nil, coded(code, what, err)
	}
	return body, final, nil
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
