package storage

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

const (
	s3EmptySHA = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b78527a5"
	s3Unsigned = "UNSIGNED-PAYLOAD"
)

type s3Provider struct {
	cfg      S3Config
	endpoint *url.URL
	client   *http.Client
	max      int64
	prefix   string
}

func newS3(cfg Config) (Provider, error) {
	u, err := parseEndpoint(cfg.S3.Endpoint)
	if err != nil {
		return nil, err
	}
	region := strings.TrimSpace(cfg.S3.Region)
	if region == "" {
		region = "us-east-1"
	}
	cfg.S3.Region = region
	return &s3Provider{
		cfg: cfg.S3, endpoint: u, max: cfg.maxBytes(),
		prefix: normalizePrefix(cfg.S3.Prefix),
		client: &http.Client{Timeout: 30 * time.Minute},
	}, nil
}

func (*s3Provider) Name() string { return "s3" }

func (p *s3Provider) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	if err := p.checkSize(size); err != nil {
		return err
	}
	if err := ValidateKey(key); err != nil {
		return err
	}
	return p.retry(ctx, func(attempt int) error {
		if attempt > 0 {
			if seeker, ok := r.(io.Seeker); ok {
				if _, err := seeker.Seek(0, io.SeekStart); err != nil {
					return err
				}
			} else {
				return fmt.Errorf("storage: s3 retry needs a seekable reader")
			}
		}
		return p.putOnce(ctx, key, r, size)
	})
}

func (p *s3Provider) putOnce(ctx context.Context, key string, r io.Reader, size int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, p.objectURL(key, nil).String(), r)
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", "application/octet-stream")
	return p.do(req, s3Unsigned, http.StatusOK, http.StatusCreated, http.StatusNoContent)
}

func (p *s3Provider) Get(ctx context.Context, key string, w io.Writer) error {
	if err := ValidateKey(key); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.objectURL(key, nil).String(), nil)
	if err != nil {
		return err
	}
	res, err := p.send(req, s3EmptySHA)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return statusError{op: "s3 get", status: res.StatusCode}
	}
	if _, err := io.Copy(w, res.Body); err != nil {
		return fmt.Errorf("storage: read s3 object: %w", err)
	}
	return nil
}

func (p *s3Provider) Stat(ctx context.Context, key string) (Object, error) {
	if err := ValidateKey(key); err != nil {
		return Object{}, err
	}
	var out Object
	err := p.retry(ctx, func(int) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, p.objectURL(key, nil).String(), nil)
		if err != nil {
			return err
		}
		res, err := p.send(req, s3EmptySHA)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode == http.StatusNotFound {
			return ErrNotFound
		}
		if res.StatusCode < 200 || res.StatusCode >= 300 {
			return statusError{op: "s3 stat", status: res.StatusCode}
		}
		out = Object{Key: key, Size: res.ContentLength, ETag: strings.Trim(res.Header.Get("ETag"), `"`)}
		if modified := res.Header.Get("Last-Modified"); modified != "" {
			out.Modified, _ = http.ParseTime(modified)
		}
		return nil
	})
	return out, err
}

func (p *s3Provider) List(ctx context.Context, prefix string) ([]Object, error) {
	if err := ValidatePrefix(prefix); err != nil {
		return nil, err
	}
	var out []Object
	token := ""
	for {
		query := url.Values{"list-type": {"2"}, "prefix": {joinKey(p.prefix, prefix)}}
		if token != "" {
			query.Set("continuation-token", token)
		}
		var page s3ListResult
		err := p.retry(ctx, func(int) error {
			page = s3ListResult{}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.listURL(query).String(), nil)
			if err != nil {
				return err
			}
			res, err := p.send(req, s3EmptySHA)
			if err != nil {
				return err
			}
			defer res.Body.Close()
			if res.StatusCode < 200 || res.StatusCode >= 300 {
				return statusError{op: "s3 list", status: res.StatusCode}
			}
			return xml.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&page)
		})
		if err != nil {
			return nil, err
		}
		for _, item := range page.Contents {
			key := trimProviderPrefix(p.prefix, item.Key)
			if !strings.HasPrefix(key, prefix) {
				continue
			}
			obj := Object{Key: key, Size: item.Size, ETag: strings.Trim(item.ETag, `"`)}
			obj.Modified, _ = time.Parse(time.RFC3339, item.LastModified)
			out = append(out, obj)
		}
		if !page.IsTruncated || page.NextContinuationToken == "" {
			break
		}
		token = page.NextContinuationToken
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (p *s3Provider) Delete(ctx context.Context, key string) error {
	if err := ValidateKey(key); err != nil {
		return err
	}
	return p.retry(ctx, func(int) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, p.objectURL(key, nil).String(), nil)
		if err != nil {
			return err
		}
		res, err := p.send(req, s3EmptySHA)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode == http.StatusNotFound {
			return nil
		}
		if res.StatusCode < 200 || res.StatusCode >= 300 {
			return statusError{op: "s3 delete", status: res.StatusCode}
		}
		return nil
	})
}

func (p *s3Provider) send(req *http.Request, payloadHash string) (*http.Response, error) {
	signAWS(req, p.cfg.AccessKey, p.cfg.SecretKey, p.cfg.Region, "s3", payloadHash, time.Now().UTC())
	return p.client.Do(req)
}

func (p *s3Provider) do(req *http.Request, payloadHash string, ok ...int) error {
	res, err := p.send(req, payloadHash)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	for _, code := range ok {
		if res.StatusCode == code {
			return nil
		}
	}
	return statusError{op: "s3 put", status: res.StatusCode}
}

func (p *s3Provider) retry(ctx context.Context, fn func(attempt int) error) error {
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

func (p *s3Provider) objectURL(key string, query url.Values) *url.URL {
	u := *p.endpoint
	physical := joinKey(p.prefix, key)
	if p.cfg.PathStyle {
		u.Path = joinURLPath(p.endpoint.Path, p.cfg.Bucket, physical)
	} else {
		u.Host = bucketHost(p.cfg.Bucket, p.endpoint)
		u.Path = joinURLPath(p.endpoint.Path, physical)
	}
	u.RawQuery = encodeQuery(query)
	return &u
}

func (p *s3Provider) listURL(query url.Values) *url.URL {
	u := *p.endpoint
	if p.cfg.PathStyle {
		u.Path = joinURLPath(p.endpoint.Path, p.cfg.Bucket)
	} else {
		u.Host = bucketHost(p.cfg.Bucket, p.endpoint)
		u.Path = joinURLPath(p.endpoint.Path)
	}
	u.RawQuery = encodeQuery(query)
	return &u
}

func (p *s3Provider) checkSize(size int64) error {
	if size < 0 {
		return fmt.Errorf("%w: unknown size", ErrInvalidKey)
	}
	if size > p.max {
		return fmt.Errorf("%w: %d > %d", ErrTooLarge, size, p.max)
	}
	return nil
}

type s3ListResult struct {
	IsTruncated           bool   `xml:"IsTruncated"`
	NextContinuationToken string `xml:"NextContinuationToken"`
	Contents              []struct {
		Key          string `xml:"Key"`
		Size         int64  `xml:"Size"`
		LastModified string `xml:"LastModified"`
		ETag         string `xml:"ETag"`
	} `xml:"Contents"`
}

type statusError struct {
	op     string
	status int
}

func (e statusError) Error() string {
	return fmt.Sprintf("storage: %s failed with status %d", e.op, e.status)
}

func retryable(err error) bool {
	var se statusError
	if errors.As(err, &se) {
		return se.status == http.StatusRequestTimeout || se.status == http.StatusTooManyRequests ||
			se.status >= 500
	}
	return !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrInvalidKey) && !errors.Is(err, ErrTooLarge)
}

func waitRetry(ctx context.Context, attempt int) error {
	delay := time.Duration(150<<attempt) * time.Millisecond
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func bucketHost(bucket string, endpoint *url.URL) string {
	host := bucket + "." + endpoint.Hostname()
	if port := endpoint.Port(); port != "" {
		host += ":" + port
	}
	return host
}

func joinURLPath(parts ...string) string {
	out := "/"
	for _, part := range parts {
		part = strings.Trim(part, "/")
		if part != "" {
			out = strings.TrimSuffix(out, "/") + "/" + part
		}
	}
	return out
}

func encodeQuery(v url.Values) string {
	if len(v) == 0 {
		return ""
	}
	keys := make([]string, 0, len(v))
	for key := range v {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var out []string
	for _, key := range keys {
		values := append([]string(nil), v[key]...)
		sort.Strings(values)
		for _, value := range values {
			out = append(out, awsEncode(key)+"="+awsEncode(value))
		}
	}
	return strings.Join(out, "&")
}

func awsEncode(v string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		c := v[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') ||
			(c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&15])
	}
	return b.String()
}
