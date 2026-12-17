package mirror

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	// defaultDirectTimeout bounds the wait for direct response headers. A
	// blocked GitHub connection should fall through to mirrors quickly, while
	// a large body that has started streaming keeps its normal budget.
	defaultDirectTimeout = 5 * time.Second
	defaultMirrorTimeout = 15 * time.Second
)

// Options tune one fetch. Zero values use the production defaults.
type Options struct {
	Mirrors       []string
	DirectTimeout time.Duration
	MirrorTimeout time.Duration
	Headers       map[string]string
	// IsGitHub overrides GitHub host detection for tests. Nil uses IsGitHubURL.
	IsGitHub func(string) bool
}

func (o Options) mirrors() []string {
	if o.Mirrors != nil {
		return o.Mirrors
	}
	return OfficialMirrors
}

func (o Options) timeout(c Candidate) time.Duration {
	if c.Mirror {
		if o.MirrorTimeout > 0 {
			return o.MirrorTimeout
		}
		return defaultMirrorTimeout
	}
	if o.DirectTimeout > 0 {
		return o.DirectTimeout
	}
	return defaultDirectTimeout
}

func (o Options) candidates(raw, mode string) []Candidate {
	if o.IsGitHub == nil {
		return Candidates(raw, mode, o.mirrors())
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	norm := ModeOrDefault(mode)
	if !o.IsGitHub(raw) {
		return []Candidate{{URL: raw}}
	}
	var out []Candidate
	if norm == ModeAuto || norm == ModeDirect {
		out = append(out, Candidate{URL: raw})
	}
	if norm == ModeAuto || norm == ModeMirror {
		for _, prefix := range o.mirrors() {
			if strings.TrimSpace(prefix) != "" {
				out = append(out, Candidate{URL: MirrorURL(prefix, raw), Mirror: true})
			}
		}
	}
	return out
}

// FetchBytes downloads a small resource into memory, trying the candidates in
// order. It falls back on connection errors, header timeouts, non-200 status
// and body read errors. The caller owns any signature or checksum check.
func FetchBytes(ctx context.Context, client *http.Client, raw, mode string, maxBytes int64, opts Options) ([]byte, string, error) {
	if client == nil {
		client = http.DefaultClient
	}
	cands := opts.candidates(raw, mode)
	if len(cands) == 0 {
		return nil, "", errors.New("empty URL")
	}
	var last error
	for _, c := range cands {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, "", ctxErr
		}
		var body []byte
		err := attempt(ctx, client, c, opts, func(resp *http.Response) error {
			if resp.StatusCode != http.StatusOK {
				return fmt.Errorf("unexpected status %d", resp.StatusCode)
			}
			b, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
			if err != nil {
				return err
			}
			if maxBytes > 0 && int64(len(b)) > maxBytes {
				return fmt.Errorf("response is larger than %d bytes", maxBytes)
			}
			body = b
			return nil
		})
		if err == nil {
			return body, c.URL, nil
		}
		last = fmt.Errorf("%s: %w", c.URL, err)
	}
	return nil, "", last
}

// FetchFile streams one resource to dst, trying candidates in order. The file
// is truncated for each attempt and left unreadable-by-others (0600). A size
// over limit is an error and moves to the next candidate.
func FetchFile(ctx context.Context, client *http.Client, raw, mode, dst string, limit int64, opts Options) (int64, string, error) {
	if client == nil {
		client = http.DefaultClient
	}
	cands := opts.candidates(raw, mode)
	if len(cands) == 0 {
		return 0, "", errors.New("empty URL")
	}
	var last error
	for _, c := range cands {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return 0, "", ctxErr
		}
		n, err := fetchFileOnce(ctx, client, c, opts, dst, limit)
		if err == nil {
			return n, c.URL, nil
		}
		last = fmt.Errorf("%s: %w", c.URL, err)
	}
	return 0, "", last
}

func fetchFileOnce(ctx context.Context, client *http.Client, c Candidate, opts Options, dst string, limit int64) (int64, error) {
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	var n int64
	err = attempt(ctx, client, c, opts, func(resp *http.Response) error {
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("unexpected status %d", resp.StatusCode)
		}
		written, copyErr := io.Copy(f, io.LimitReader(resp.Body, limit+1))
		n = written
		if copyErr != nil {
			return copyErr
		}
		if limit > 0 && written > limit {
			return fmt.Errorf("response exceeds %d bytes", limit)
		}
		return nil
	})
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = f.Truncate(0)
		return 0, err
	}
	return n, nil
}

func attempt(ctx context.Context, client *http.Client, c Candidate, opts Options, handle func(*http.Response) error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL, nil)
	if err != nil {
		return err
	}
	for k, v := range opts.Headers {
		req.Header.Set(k, v)
	}
	attemptCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if timeout := opts.timeout(c); timeout > 0 {
		timer := time.AfterFunc(timeout, cancel)
		defer timer.Stop()
		// The timer only guards the wait for headers. Once Do returns, cancel
		// the timer so a streaming body keeps its caller-owned budget.
		resp, err := client.Do(req.WithContext(attemptCtx))
		timer.Stop()
		if err != nil {
			return err
		}
		return finishResponse(resp, handle)
	}
	resp, err := client.Do(req.WithContext(attemptCtx))
	if err != nil {
		return err
	}
	return finishResponse(resp, handle)
}

func finishResponse(resp *http.Response, handle func(*http.Response) error) error {
	defer resp.Body.Close()
	return handle(resp)
}
