package storage

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"saopanel/internal/core/rt"
)

const (
	rcloneGetChunk = 2 << 20
	rcloneListMax  = 10000
)

type rcloneProvider struct {
	base   *url.URL
	user   string
	pass   string
	fs     string
	root   string
	prefix string
	max    int64
	client *http.Client
}

func newRclone(cfg Config) (Provider, error) {
	u, err := parseRcloneURL(cfg.Rclone.RCURL)
	if err != nil {
		return nil, err
	}
	name, root, err := splitRcloneRemote(cfg.Rclone.Remote)
	if err != nil {
		return nil, err
	}
	return &rcloneProvider{
		base: u, user: cfg.Rclone.Username, pass: cfg.Rclone.Password,
		fs: name + ":", root: root, prefix: normalizePrefix(cfg.Rclone.Prefix),
		max: cfg.maxBytes(), client: &http.Client{
			Timeout: 30 * time.Minute,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return errors.New("storage: rclone rc redirects are not allowed")
			},
		},
	}, nil
}

func (*rcloneProvider) Name() string { return "rclone" }

func (p *rcloneProvider) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	if err := p.checkSize(size); err != nil {
		return err
	}
	_, dir, name, err := p.objectPath(key)
	if err != nil {
		return err
	}
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	done := make(chan error, 1)
	rt.Go("storage.rclone.upload", func(context.Context) {
		var uploadErr error
		defer func() {
			pw.CloseWithError(uploadErr)
			done <- uploadErr
		}()
		uploadErr = writeRcloneUpload(mw, r, size, name)
		if uploadErr == nil {
			uploadErr = mw.Close()
		}
	})
	target := p.endpoint("operations/uploadfile")
	q := target.Query()
	q.Set("fs", p.fs)
	q.Set("remote", dir)
	target.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), pr)
	if err != nil {
		_ = pr.CloseWithError(err)
		<-done
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	res, err := p.send(req)
	if err != nil {
		_ = pr.CloseWithError(err)
		<-done
		return fmt.Errorf("storage: rclone upload: %w", err)
	}
	defer res.Body.Close()
	if err := p.responseError(res, "upload"); err != nil {
		_ = pr.CloseWithError(err)
		<-done
		return err
	}
	return <-done
}

func writeRcloneUpload(mw *multipart.Writer, r io.Reader, size int64, name string) error {
	part, err := mw.CreateFormFile("file", name)
	if err != nil {
		return err
	}
	n, err := io.Copy(part, io.LimitReader(r, size+1))
	if err != nil {
		return fmt.Errorf("storage: rclone upload body: %w", err)
	}
	if n != size {
		return fmt.Errorf("storage: rclone upload size %d does not match declared %d", n, size)
	}
	return nil
}

func (p *rcloneProvider) Get(ctx context.Context, key string, w io.Writer) error {
	obj, err := p.Stat(ctx, key)
	if err != nil {
		return err
	}
	if obj.Size > p.max {
		return fmt.Errorf("%w: %d > %d", ErrTooLarge, obj.Size, p.max)
	}
	remote, _, _, err := p.objectPath(key)
	if err != nil {
		return err
	}
	var offset int64
	for offset < obj.Size {
		count := minInt64(rcloneGetChunk, obj.Size-offset)
		var out struct {
			Result string `json:"result"`
		}
		body := map[string]any{
			"fs": p.fs, "remote": remote, "offset": offset,
			"count": count, "maxSize": count, "base64": true,
		}
		if err := p.call(ctx, "operations/getfile", body, &out); err != nil {
			return err
		}
		data, err := base64.StdEncoding.DecodeString(out.Result)
		if err != nil {
			return fmt.Errorf("storage: rclone getfile returned invalid base64: %w", err)
		}
		if len(data) == 0 || int64(len(data)) > count {
			return fmt.Errorf("storage: rclone getfile returned an invalid chunk")
		}
		n, err := w.Write(data)
		if err != nil {
			return fmt.Errorf("storage: write rclone object: %w", err)
		}
		if n != len(data) {
			return io.ErrShortWrite
		}
		offset += int64(n)
	}
	if offset != obj.Size {
		return fmt.Errorf("storage: rclone object size changed during read")
	}
	return nil
}

func (p *rcloneProvider) Stat(ctx context.Context, key string) (Object, error) {
	remote, _, _, err := p.objectPath(key)
	if err != nil {
		return Object{}, err
	}
	var out struct {
		Item *rcloneItem `json:"item"`
	}
	err = p.call(ctx, "operations/stat", map[string]any{
		"fs": p.fs, "remote": remote, "opt": map[string]any{"filesOnly": true},
	}, &out)
	if err != nil {
		var se *rcloneStatusError
		if errors.As(err, &se) && se.Status == http.StatusNotFound {
			return p.statViaList(ctx, key)
		}
		return Object{}, err
	}
	return itemObject(key, out.Item)
}

func (p *rcloneProvider) statViaList(ctx context.Context, key string) (Object, error) {
	items, err := p.list(ctx, rcloneDir(key))
	if err != nil {
		return Object{}, err
	}
	base := key[strings.LastIndex(key, "/")+1:]
	for _, item := range items {
		if item.Name == base || item.Path == key {
			return itemObject(key, &item)
		}
	}
	return Object{}, ErrNotFound
}

func (p *rcloneProvider) List(ctx context.Context, prefix string) ([]Object, error) {
	if err := ValidatePrefix(prefix); err != nil {
		return nil, err
	}
	items, err := p.list(ctx, prefix)
	if errors.Is(err, ErrNotFound) {
		return []Object{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]Object, 0, len(items))
	for _, item := range items {
		if item.IsDir {
			continue
		}
		key := p.listedKey(prefix, item)
		if err := ValidateKey(key); err != nil {
			continue
		}
		out = append(out, Object{
			Key: key, Size: item.Size, Modified: item.ModTime, ETag: item.Hash,
		})
		if len(out) > rcloneListMax {
			return nil, fmt.Errorf("storage: rclone listing exceeds %d objects", rcloneListMax)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (p *rcloneProvider) listedKey(prefix string, item rcloneItem) string {
	path := strings.Trim(strings.TrimSpace(item.Path), "/")
	if path == "" {
		path = strings.TrimSpace(item.Name)
	}
	base := joinKey(p.root, p.prefix)
	if base != "" {
		path = strings.TrimPrefix(path, base)
	}
	path = strings.TrimPrefix(path, "/")
	if prefix != "" && strings.HasPrefix(path, prefix) {
		return path
	}
	return joinKey(prefix, path)
}

func (p *rcloneProvider) list(ctx context.Context, prefix string) ([]rcloneItem, error) {
	remote := strings.TrimSuffix(joinKey(p.root, joinKey(p.prefix, prefix)), "/")
	var out struct {
		List []rcloneItem `json:"list"`
	}
	err := p.call(ctx, "operations/list", map[string]any{
		"fs": p.fs, "remote": remote,
		"opt": map[string]any{"recurse": true, "filesOnly": true},
	}, &out)
	if err != nil {
		var se *rcloneStatusError
		if errors.As(err, &se) && se.Status == http.StatusNotFound {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if len(out.List) > rcloneListMax {
		return nil, fmt.Errorf("storage: rclone listing exceeds %d objects", rcloneListMax)
	}
	return out.List, nil
}

func (p *rcloneProvider) Delete(ctx context.Context, key string) error {
	remote, _, _, err := p.objectPath(key)
	if err != nil {
		return err
	}
	err = p.call(ctx, "operations/deletefile", map[string]any{
		"fs": p.fs, "remote": remote,
	}, nil)
	if err != nil {
		var se *rcloneStatusError
		if errors.As(err, &se) && se.Status == http.StatusNotFound {
			return nil
		}
	}
	return err
}

func (p *rcloneProvider) objectPath(key string) (full, dir, name string, err error) {
	if err := ValidateKey(key); err != nil {
		return "", "", "", err
	}
	if err := ValidatePrefix(p.root); err != nil {
		return "", "", "", fmt.Errorf("%w: rclone root: %v", ErrInvalidKey, err)
	}
	full = joinKey(p.root, joinKey(p.prefix, key))
	parts := strings.Split(full, "/")
	if len(parts) == 0 || parts[len(parts)-1] == "" {
		return "", "", "", fmt.Errorf("%w: empty rclone object name", ErrInvalidKey)
	}
	dir = strings.Join(parts[:len(parts)-1], "/")
	name = parts[len(parts)-1]
	return full, dir, name, nil
}

func (p *rcloneProvider) checkSize(size int64) error {
	if size < 0 {
		return fmt.Errorf("%w: unknown size", ErrInvalidKey)
	}
	if size > p.max {
		return fmt.Errorf("%w: %d > %d", ErrTooLarge, size, p.max)
	}
	return nil
}

type rcloneItem struct {
	Path    string    `json:"Path"`
	Name    string    `json:"Name"`
	Size    int64     `json:"Size"`
	ModTime time.Time `json:"ModTime"`
	IsDir   bool      `json:"IsDir"`
	Hash    string    `json:"-"`
}

func itemObject(key string, item *rcloneItem) (Object, error) {
	if item == nil || item.IsDir {
		return Object{}, ErrNotFound
	}
	return Object{Key: key, Size: item.Size, Modified: item.ModTime}, nil
}

func rcloneDir(key string) string {
	i := strings.LastIndex(key, "/")
	if i < 0 {
		return ""
	}
	return key[:i]
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
