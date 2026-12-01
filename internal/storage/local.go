package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// localProvider is the v1 fallback: a directory the process already owns.
type localProvider struct {
	root   string
	prefix string
	max    int64
}

func newLocal(cfg Config) (Provider, error) {
	root, err := filepath.Abs(filepath.Clean(cfg.Local.Root))
	if err != nil {
		return nil, fmt.Errorf("storage: resolve local root: %w", err)
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("storage: create local root: %w", err)
	}
	return &localProvider{root: root, prefix: normalizePrefix(cfg.Local.Prefix), max: cfg.maxBytes()}, nil
}

func (*localProvider) Name() string { return "local" }

func (p *localProvider) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	if err := p.checkSize(size); err != nil {
		return err
	}
	path, err := p.path(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("storage: create local directory: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".upload-*")
	if err != nil {
		return fmt.Errorf("storage: create local temp: %w", err)
	}
	name := tmp.Name()
	ok := false
	defer func() {
		_ = tmp.Close()
		if !ok {
			_ = os.Remove(name)
		}
	}()
	if err := copyExact(ctx, tmp, r, size); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("storage: sync local object: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("storage: close local object: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("storage: publish local object: %w", err)
	}
	ok = true
	return nil
}

func (p *localProvider) Get(ctx context.Context, key string, w io.Writer) error {
	path, err := p.path(key)
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("storage: open local object: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return ErrNotFound
	}
	if _, err := io.Copy(w, f); err != nil {
		return fmt.Errorf("storage: read local object: %w", err)
	}
	return ctx.Err()
}

func (p *localProvider) Stat(ctx context.Context, key string) (Object, error) {
	if err := ctx.Err(); err != nil {
		return Object{}, err
	}
	path, err := p.path(key)
	if err != nil {
		return Object{}, err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return Object{}, ErrNotFound
	}
	if err != nil {
		return Object{}, fmt.Errorf("storage: stat local object: %w", err)
	}
	if !info.Mode().IsRegular() {
		return Object{}, ErrNotFound
	}
	return Object{Key: key, Size: info.Size(), Modified: info.ModTime()}, nil
}

func (p *localProvider) List(ctx context.Context, prefix string) ([]Object, error) {
	if err := ValidatePrefix(prefix); err != nil {
		return nil, err
	}
	fullPrefix := joinKey(p.prefix, prefix)
	out := make([]Object, 0, 16)
	err := filepath.WalkDir(p.root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(p.root, path)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(rel)
		if !strings.HasPrefix(key, fullPrefix) {
			return nil
		}
		out = append(out, Object{
			Key: trimProviderPrefix(p.prefix, key), Size: info.Size(), Modified: info.ModTime(),
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("storage: list local objects: %w", err)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (p *localProvider) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path, err := p.path(key)
	if err != nil {
		return err
	}
	err = os.Remove(path)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return fmt.Errorf("storage: delete local object: %w", err)
}

func (p *localProvider) path(key string) (string, error) {
	if err := ValidateKey(key); err != nil {
		return "", err
	}
	path := filepath.Join(p.root, filepath.FromSlash(joinKey(p.prefix, key)))
	rel, err := filepath.Rel(p.root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: path escapes local root", ErrInvalidKey)
	}
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: symlink target", ErrInvalidKey)
	}
	return path, nil
}

func (p *localProvider) checkSize(size int64) error {
	if size < 0 {
		return fmt.Errorf("%w: unknown size", ErrInvalidKey)
	}
	if size > p.max {
		return fmt.Errorf("%w: %d > %d", ErrTooLarge, size, p.max)
	}
	return nil
}

// copyExact writes exactly size bytes and refuses an oversized reader, so a
// caller cannot silently upload a different object than the one it declared.
func copyExact(ctx context.Context, dst io.Writer, src io.Reader, size int64) error {
	n, err := io.Copy(dst, io.LimitReader(src, size))
	if err != nil {
		return fmt.Errorf("storage: copy object: %w", err)
	}
	if n != size {
		return fmt.Errorf("storage: object size %d does not match declared %d", n, size)
	}
	var extra [1]byte
	if m, readErr := src.Read(extra[:]); m > 0 {
		return fmt.Errorf("%w: reader has more than %d bytes", ErrTooLarge, size)
	} else if readErr != nil && readErr != io.EOF {
		return fmt.Errorf("storage: inspect object size: %w", readErr)
	}
	return ctx.Err()
}
