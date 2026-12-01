package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const davBody = `<?xml version="1.0" encoding="utf-8"?>
<d:propfind xmlns:d="DAV:"><d:prop><d:resourcetype/><d:getcontentlength/><d:getlastmodified/></d:prop></d:propfind>`

type webDAVProvider struct {
	base       *url.URL
	user       string
	pass       string
	max        int64
	prefix     string
	client     *http.Client
	noRedirect *http.Client
}

func newWebDAV(cfg Config) (Provider, error) {
	u, err := parseEndpoint(cfg.WebDAV.BaseURL)
	if err != nil {
		return nil, err
	}
	return &webDAVProvider{
		base: u, user: cfg.WebDAV.Username, pass: cfg.WebDAV.Password,
		max: cfg.maxBytes(), prefix: normalizePrefix(cfg.WebDAV.Prefix),
		client: &http.Client{Timeout: 30 * time.Minute},
		noRedirect: &http.Client{
			Timeout: 30 * time.Minute,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

func (*webDAVProvider) Name() string { return "webdav" }

func (p *webDAVProvider) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	if err := p.checkSize(size); err != nil {
		return err
	}
	if err := ValidateKey(key); err != nil {
		return err
	}
	return p.retry(ctx, func(attempt int) error {
		if attempt > 0 {
			seeker, ok := r.(io.Seeker)
			if !ok {
				return fmt.Errorf("storage: webdav retry needs a seekable reader")
			}
			if _, err := seeker.Seek(0, io.SeekStart); err != nil {
				return err
			}
		}
		return p.putOnce(ctx, key, r, size)
	})
}

func (p *webDAVProvider) putOnce(ctx context.Context, key string, r io.Reader, size int64) error {
	if err := p.ensureCollections(ctx, key); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, p.objectURL(key).String(), r)
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", "application/octet-stream")
	res, err := p.send(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return nil
	}
	return statusError{op: "webdav put", status: res.StatusCode}
}

func (p *webDAVProvider) Get(ctx context.Context, key string, w io.Writer) error {
	if err := ValidateKey(key); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.objectURL(key).String(), nil)
	if err != nil {
		return err
	}
	res, err := p.send(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return statusError{op: "webdav get", status: res.StatusCode}
	}
	if _, err := io.Copy(w, res.Body); err != nil {
		return fmt.Errorf("storage: read webdav object: %w", err)
	}
	return nil
}

func (p *webDAVProvider) Stat(ctx context.Context, key string) (Object, error) {
	if err := ValidateKey(key); err != nil {
		return Object{}, err
	}
	ms, err := p.propfind(ctx, p.objectURL(key), "0")
	if err != nil {
		return Object{}, err
	}
	for _, res := range ms.Responses {
		prop := firstProp(res)
		if prop == nil || prop.ResourceType.Collection != nil {
			continue
		}
		out := Object{Key: key, Size: parseDAVLength(prop.ContentLength)}
		if t, err := time.Parse(time.RFC1123, prop.LastModified); err == nil {
			out.Modified = t
		}
		return out, nil
	}
	return Object{}, ErrNotFound
}

func (p *webDAVProvider) List(ctx context.Context, prefix string) ([]Object, error) {
	if err := ValidatePrefix(prefix); err != nil {
		return nil, err
	}
	out := make([]Object, 0, 16)
	seen := map[string]bool{}
	if err := p.walkCollection(ctx, p.collectionURL(prefix), prefix, 0, seen, &out); err != nil {
		if errors.Is(err, ErrNotFound) {
			return []Object{}, nil
		}
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (p *webDAVProvider) walkCollection(ctx context.Context, u *url.URL, prefix string,
	depth int, seen map[string]bool, out *[]Object) error {
	if depth > 16 {
		return fmt.Errorf("storage: webdav listing depth exceeded")
	}
	if len(seen) > 10000 {
		return fmt.Errorf("storage: webdav listing is too large")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if seen[u.String()] {
		return nil
	}
	seen[u.String()] = true
	ms, err := p.propfind(ctx, u, "1")
	if err != nil {
		return err
	}
	for _, res := range ms.Responses {
		prop := firstProp(res)
		if prop == nil {
			continue
		}
		href, err := p.hrefURL(res.Href, u)
		if err != nil {
			continue
		}
		key, err := p.keyFromHref(href)
		if err != nil || key == "" || !strings.HasPrefix(key, prefix) {
			continue
		}
		if prop.ResourceType.Collection != nil {
			if err := p.walkCollection(ctx, href, prefix, depth+1, seen, out); err != nil {
				if !errors.Is(err, ErrNotFound) {
					return err
				}
			}
			continue
		}
		obj := Object{Key: key, Size: parseDAVLength(prop.ContentLength)}
		if t, err := time.Parse(time.RFC1123, prop.LastModified); err == nil {
			obj.Modified = t
		}
		*out = append(*out, obj)
	}
	return nil
}

func (p *webDAVProvider) Delete(ctx context.Context, key string) error {
	if err := ValidateKey(key); err != nil {
		return err
	}
	return p.retry(ctx, func(int) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, p.objectURL(key).String(), nil)
		if err != nil {
			return err
		}
		res, err := p.send(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode == http.StatusNotFound {
			return nil
		}
		if res.StatusCode < 200 || res.StatusCode >= 300 {
			return statusError{op: "webdav delete", status: res.StatusCode}
		}
		return nil
	})
}

func (p *webDAVProvider) propfind(ctx context.Context, u *url.URL, depth string) (*davMultistatus, error) {
	var out davMultistatus
	err := p.retry(ctx, func(int) error {
		req, err := http.NewRequestWithContext(ctx, "PROPFIND", u.String(), bytes.NewReader([]byte(davBody)))
		if err != nil {
			return err
		}
		req.Header.Set("Depth", depth)
		req.Header.Set("Content-Type", "application/xml; charset=utf-8")
		res, err := p.send(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode == http.StatusNotFound {
			return ErrNotFound
		}
		if res.StatusCode != http.StatusMultiStatus && res.StatusCode != http.StatusOK {
			return statusError{op: "webdav propfind", status: res.StatusCode}
		}
		out = davMultistatus{}
		return decodeDAV(res.Body, &out)
	})
	return &out, err
}

func (p *webDAVProvider) send(req *http.Request) (*http.Response, error) {
	if p.user != "" || p.pass != "" {
		req.SetBasicAuth(p.user, p.pass)
	}
	return p.client.Do(req)
}

// sendNoRedirect keeps MKCOL responses visible so callers can distinguish
// "already exists" from a redirect that served an unrelated page.
func (p *webDAVProvider) sendNoRedirect(req *http.Request) (*http.Response, error) {
	if p.user != "" || p.pass != "" {
		req.SetBasicAuth(p.user, p.pass)
	}
	return p.noRedirect.Do(req)
}

func (p *webDAVProvider) objectURL(key string) *url.URL {
	u := *p.base
	u.Path = joinURLPath(p.base.Path, p.prefix, key)
	u.RawPath = ""
	u.RawQuery = ""
	return &u
}

func (p *webDAVProvider) collectionURL(prefix string) *url.URL {
	u := *p.base
	u.Path = strings.TrimSuffix(joinURLPath(p.base.Path, p.prefix, prefix), "/") + "/"
	u.RawPath = ""
	u.RawQuery = ""
	return &u
}

func (p *webDAVProvider) hrefURL(href string, base *url.URL) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(href))
	if err != nil {
		return nil, err
	}
	return base.ResolveReference(u), nil
}

func (p *webDAVProvider) keyFromHref(u *url.URL) (string, error) {
	path, err := url.PathUnescape(u.EscapedPath())
	if err != nil {
		return "", err
	}
	basePath, err := url.PathUnescape(p.base.Path)
	if err != nil {
		basePath = p.base.Path
	}
	basePath = strings.TrimSuffix(basePath, "/")
	path = strings.TrimPrefix(path, basePath)
	path = strings.TrimPrefix(path, "/")
	key := trimProviderPrefix(p.prefix, path)
	if key == path && p.prefix != "" {
		return "", ErrNotFound
	}
	if err := ValidateKey(key); err != nil {
		return "", err
	}
	return key, nil
}

func (p *webDAVProvider) retry(ctx context.Context, fn func(attempt int) error) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if err = fn(attempt); err == nil {
			return nil
		}
		if !retryable(err) || ctx.Err() != nil {
			return err
		}
		if err := waitRetry(ctx, attempt); err != nil {
			return err
		}
	}
	return err
}

func (p *webDAVProvider) checkSize(size int64) error {
	if size < 0 {
		return fmt.Errorf("%w: unknown size", ErrInvalidKey)
	}
	if size > p.max {
		return fmt.Errorf("%w: %d > %d", ErrTooLarge, size, p.max)
	}
	return nil
}

func parseDAVLength(raw string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	return n
}

func firstProp(res davResponse) *davProp {
	for i := range res.Propstats {
		if res.Propstats[i].Status == "" || strings.Contains(res.Propstats[i].Status, " 200 ") {
			return &res.Propstats[i].Prop
		}
	}
	if len(res.Propstats) > 0 {
		return &res.Propstats[0].Prop
	}
	return nil
}
