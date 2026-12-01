package storage

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

// DefaultRcloneRCURL is the default endpoint of a local `rclone rcd`.
const DefaultRcloneRCURL = "http://127.0.0.1:5572"

// LocalConfig is the no-dependency provider. Root is the only tree it writes.
type LocalConfig struct {
	Root   string `json:"root" yaml:"root"`
	Prefix string `json:"prefix" yaml:"prefix"`
}

// S3Config is compatible with S3, MinIO, R2, OSS and COS through SigV4.
type S3Config struct {
	Endpoint  string `json:"endpoint" yaml:"endpoint"`
	Region    string `json:"region" yaml:"region"`
	Bucket    string `json:"bucket" yaml:"bucket"`
	AccessKey string `json:"access_key" yaml:"access_key"`
	SecretKey string `json:"secret_key" yaml:"secret_key"`
	PathStyle bool   `json:"path_style" yaml:"path_style"`
	Prefix    string `json:"prefix" yaml:"prefix"`
}

// WebDAVConfig is one RFC 4918 collection tree.
type WebDAVConfig struct {
	BaseURL  string `json:"base_url" yaml:"base_url"`
	Username string `json:"username" yaml:"username"`
	Password string `json:"password" yaml:"password"`
	Prefix   string `json:"prefix" yaml:"prefix"`
}

// RcloneConfig talks to an already-running `rclone rcd` HTTP server. The
// process is never forked by the panel.
type RcloneConfig struct {
	RCURL    string `json:"rc_url" yaml:"rc_url"`
	Username string `json:"username" yaml:"username"`
	Password string `json:"password" yaml:"password"`
	Remote   string `json:"remote" yaml:"remote"`
	Prefix   string `json:"prefix" yaml:"prefix"`
}

// Config is the resolved backup.remote block. Secrets never leave this value
// through Status or logs.
type Config struct {
	Provider      string       `json:"provider" yaml:"provider"`
	Enabled       bool         `json:"enabled" yaml:"enabled"`
	AutoUpload    bool         `json:"auto_upload" yaml:"auto_upload"`
	RetentionDays int          `json:"retention" yaml:"retention"`
	Keep          int          `json:"keep" yaml:"keep"`
	MaxBytes      int64        `json:"max_bytes" yaml:"max_bytes"`
	Local         LocalConfig  `json:"local" yaml:"local"`
	S3            S3Config     `json:"s3" yaml:"s3"`
	WebDAV        WebDAVConfig `json:"webdav" yaml:"webdav"`
	Rclone        RcloneConfig `json:"rclone" yaml:"rclone"`
}

// DefaultMaxBytes is a guardrail against a configured provider silently
// accepting an unbounded upload. Operators can lower it; 64 GiB keeps normal
// site archives working.
const DefaultMaxBytes int64 = 64 << 30

func (c Config) provider() string {
	return strings.ToLower(strings.TrimSpace(c.Provider))
}

func (c Config) maxBytes() int64 {
	if c.MaxBytes > 0 {
		return c.MaxBytes
	}
	return DefaultMaxBytes
}

// Prefix returns the adapter-specific prefix, the value safe to show in UI.
func (c Config) Prefix() string {
	switch c.provider() {
	case "s3":
		return c.S3.Prefix
	case "webdav":
		return c.WebDAV.Prefix
	case "rclone":
		return c.Rclone.Prefix
	default:
		return c.Local.Prefix
	}
}

// Validate checks the selected adapter without making a network call.
func (c Config) Validate() error {
	if c.RetentionDays < 0 || c.Keep < 0 || c.maxBytes() <= 0 {
		return fmt.Errorf("storage: retention and size limits must not be negative")
	}
	if !c.Enabled {
		return nil
	}
	switch c.provider() {
	case "local":
		if strings.TrimSpace(c.Local.Root) == "" {
			return fmt.Errorf("storage: local.root is required")
		}
		return ValidatePrefix(c.Local.Prefix)
	case "s3":
		if _, err := parseEndpoint(c.S3.Endpoint); err != nil {
			return err
		}
		if strings.TrimSpace(c.S3.Bucket) == "" || strings.TrimSpace(c.S3.AccessKey) == "" ||
			strings.TrimSpace(c.S3.SecretKey) == "" {
			return fmt.Errorf("storage: s3 endpoint, bucket, access_key and secret_key are required")
		}
		if strings.ContainsAny(c.S3.Bucket, "/\\\x00\r\n") {
			return fmt.Errorf("storage: invalid s3 bucket")
		}
		return ValidatePrefix(c.S3.Prefix)
	case "webdav":
		if _, err := parseEndpoint(c.WebDAV.BaseURL); err != nil {
			return err
		}
		return ValidatePrefix(c.WebDAV.Prefix)
	case "rclone":
		if _, err := parseRcloneURL(c.Rclone.RCURL); err != nil {
			return err
		}
		if _, _, err := splitRcloneRemote(c.Rclone.Remote); err != nil {
			return err
		}
		return ValidatePrefix(c.Rclone.Prefix)
	default:
		return fmt.Errorf("storage: unsupported provider %q", c.Provider)
	}
}

func parseEndpoint(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("storage: endpoint is required")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("storage: invalid endpoint")
	}
	if u.User != nil {
		return nil, fmt.Errorf("storage: endpoint must not contain credentials")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && loopbackHost(u.Hostname())) {
		return nil, fmt.Errorf("storage: endpoint must use https (loopback http is allowed for tests)")
	}
	if strings.ContainsAny(raw, "\x00\r\n") {
		return nil, fmt.Errorf("storage: invalid endpoint characters")
	}
	return u, nil
}

func loopbackHost(host string) bool {
	host = strings.Trim(strings.ToLower(host), "[]")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func parseRcloneURL(raw string) (*url.URL, error) {
	if strings.TrimSpace(raw) == "" {
		raw = DefaultRcloneRCURL
	}
	u, err := parseEndpoint(raw)
	if err != nil {
		return nil, fmt.Errorf("storage: invalid rclone rc_url: %w", err)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("storage: rclone rc_url must not contain a query or fragment")
	}
	return u, nil
}

func splitRcloneRemote(raw string) (name, path string, err error) {
	raw = strings.TrimSpace(raw)
	i := strings.IndexByte(raw, ':')
	if i <= 0 {
		return "", "", fmt.Errorf("storage: rclone remote must look like remote:path")
	}
	name = raw[:i]
	path = raw[i+1:]
	if len(name) > 128 || strings.ContainsAny(name, " \t\r\n/\\") {
		return "", "", fmt.Errorf("storage: invalid rclone remote name")
	}
	if strings.ContainsAny(path, "\x00\r\n\\") {
		return "", "", fmt.Errorf("storage: invalid rclone remote path")
	}
	path = strings.Trim(path, "/")
	if err := ValidatePrefix(path); err != nil {
		return "", "", fmt.Errorf("storage: invalid rclone remote path: %w", err)
	}
	return name, path, nil
}
