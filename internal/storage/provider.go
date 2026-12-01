// Package storage defines the provider-neutral door backups use for remote
// copies. Business code only sees Provider; S3, WebDAV, rclone and Local are
// adapters.
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// Object is the metadata every provider can return without reading a body.
type Object struct {
	Key      string    `json:"key"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified,omitempty"`
	ETag     string    `json:"etag,omitempty"`
}

// Provider is the only backup storage interface. Keys are slash-separated,
// relative object names; provider prefixes are applied by the adapter.
type Provider interface {
	Name() string
	Put(ctx context.Context, key string, r io.Reader, size int64) error
	Get(ctx context.Context, key string, w io.Writer) error
	Stat(ctx context.Context, key string) (Object, error)
	List(ctx context.Context, prefix string) ([]Object, error)
	Delete(ctx context.Context, key string) error
}

// Errors callers can branch on without inspecting provider text.
var (
	ErrNotFound      = errors.New("storage: object not found")
	ErrNotConfigured = errors.New("storage: remote backup is not configured")
	ErrInvalidKey    = errors.New("storage: invalid object key")
	ErrTooLarge      = errors.New("storage: object exceeds the size limit")
)

// ValidateKey rejects anything that could escape a provider prefix or turn
// into a local path traversal. A key is a relative slash path, never a URL.
func ValidateKey(key string) error {
	if key == "" || len(key) > 1024 {
		return fmt.Errorf("%w: key length must be 1..1024", ErrInvalidKey)
	}
	if strings.HasPrefix(key, "/") || strings.HasSuffix(key, "/") {
		return fmt.Errorf("%w: key must not start or end with /", ErrInvalidKey)
	}
	if strings.Contains(key, `\`) {
		return fmt.Errorf("%w: backslash is not allowed", ErrInvalidKey)
	}
	for _, r := range key {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: control character", ErrInvalidKey)
		}
	}
	lower := strings.ToLower(key)
	if strings.Contains(lower, "%2e") || strings.Contains(lower, "%2f") {
		return fmt.Errorf("%w: encoded path separator", ErrInvalidKey)
	}
	for _, part := range strings.Split(key, "/") {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("%w: empty or dot path segment", ErrInvalidKey)
		}
	}
	return nil
}

// ValidatePrefix accepts an empty prefix or a directory-like slash path.
func ValidatePrefix(prefix string) error {
	if prefix == "" {
		return nil
	}
	if strings.HasPrefix(prefix, "/") || strings.Contains(prefix, `\`) {
		return fmt.Errorf("%w: prefix must be a relative slash path", ErrInvalidKey)
	}
	for _, r := range prefix {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: control character in prefix", ErrInvalidKey)
		}
	}
	for _, part := range strings.Split(strings.TrimSuffix(prefix, "/"), "/") {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("%w: invalid prefix segment", ErrInvalidKey)
		}
	}
	return nil
}

func normalizePrefix(prefix string) string {
	prefix = strings.TrimSpace(strings.ReplaceAll(prefix, `\`, "/"))
	prefix = strings.Trim(prefix, "/")
	if prefix == "" {
		return ""
	}
	return prefix + "/"
}

func joinKey(prefix, key string) string {
	prefix = normalizePrefix(prefix)
	if prefix == "" {
		return key
	}
	return prefix + strings.TrimPrefix(key, "/")
}

func trimProviderPrefix(prefix, key string) string {
	prefix = normalizePrefix(prefix)
	return strings.TrimPrefix(key, prefix)
}
