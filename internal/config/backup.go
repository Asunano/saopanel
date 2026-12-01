package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
	"saopanel/internal/storage"
)

// Backup is the backup.remote block. It is optional because v1 keeps local
// backups working with no cloud account.
type Backup struct {
	Remote RemoteBackup `yaml:"remote"`
}

// RemoteBackup is the YAML/UI-facing shape. The password and secret key are
// deliberately never included in Status or in any log line.
type RemoteBackup struct {
	Provider   string       `yaml:"provider" json:"provider"`
	Enabled    bool         `yaml:"enabled" json:"enabled"`
	AutoUpload *bool        `yaml:"auto_upload" json:"auto_upload,omitempty"`
	Retention  int          `yaml:"retention" json:"retention,omitempty"`
	Keep       int          `yaml:"keep" json:"keep,omitempty"`
	MaxBytes   int64        `yaml:"max_bytes" json:"max_bytes,omitempty"`
	Local      RemoteLocal  `yaml:"local" json:"local"`
	S3         RemoteS3     `yaml:"s3" json:"s3"`
	WebDAV     RemoteWebDAV `yaml:"webdav" json:"webdav"`
	Rclone     RemoteRclone `yaml:"rclone" json:"rclone"`
}

type RemoteLocal struct {
	Root   string `yaml:"root" json:"root,omitempty"`
	Prefix string `yaml:"prefix" json:"prefix,omitempty"`
}

type RemoteS3 struct {
	Endpoint  string `yaml:"endpoint" json:"endpoint,omitempty"`
	Region    string `yaml:"region" json:"region,omitempty"`
	Bucket    string `yaml:"bucket" json:"bucket,omitempty"`
	AccessKey string `yaml:"access_key" json:"access_key,omitempty"`
	SecretKey string `yaml:"secret_key" json:"-"`
	PathStyle bool   `yaml:"path_style" json:"path_style,omitempty"`
	Prefix    string `yaml:"prefix" json:"prefix,omitempty"`
}

type RemoteWebDAV struct {
	BaseURL  string `yaml:"base_url" json:"base_url,omitempty"`
	Username string `yaml:"username" json:"username,omitempty"`
	Password string `yaml:"password" json:"-"`
	Prefix   string `yaml:"prefix" json:"prefix,omitempty"`
}

func (b *Backup) normalize() {
	b.Remote.normalize()
}

func (r *RemoteBackup) normalize() {
	r.Provider = strings.ToLower(strings.TrimSpace(r.Provider))
	r.Local.Root = strings.TrimSpace(r.Local.Root)
	r.Local.Prefix = strings.TrimSpace(r.Local.Prefix)
	r.S3.Endpoint = strings.TrimSpace(r.S3.Endpoint)
	r.S3.Region = strings.TrimSpace(r.S3.Region)
	r.S3.Bucket = strings.TrimSpace(r.S3.Bucket)
	r.S3.AccessKey = strings.TrimSpace(r.S3.AccessKey)
	r.S3.SecretKey = strings.TrimSpace(r.S3.SecretKey)
	r.S3.Prefix = strings.TrimSpace(r.S3.Prefix)
	r.WebDAV.BaseURL = strings.TrimSpace(r.WebDAV.BaseURL)
	r.WebDAV.Username = strings.TrimSpace(r.WebDAV.Username)
	r.WebDAV.Password = strings.TrimSpace(r.WebDAV.Password)
	r.WebDAV.Prefix = strings.TrimSpace(r.WebDAV.Prefix)
	r.Rclone.normalize()
}

func (r RemoteBackup) AutoUploadEnabled() bool {
	return r.AutoUpload == nil || *r.AutoUpload
}

// StorageConfig resolves defaults without touching the network. A disabled
// block still returns a status view; storage.New will return nil.
func (r RemoteBackup) StorageConfig(defaultLocalDir string) storage.Config {
	provider := strings.ToLower(strings.TrimSpace(r.Provider))
	if provider == "" {
		provider = "local"
	}
	localRoot := strings.TrimSpace(r.Local.Root)
	if localRoot == "" {
		localRoot = defaultLocalDir
	}
	if localRoot != "" {
		localRoot = filepath.Clean(localRoot)
	}
	prefix := func(v string, fallback string) string {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
		return fallback
	}
	retention := r.Retention
	if retention == 0 {
		retention = 30
	}
	maxBytes := r.MaxBytes
	if maxBytes <= 0 {
		maxBytes = storage.DefaultMaxBytes
	}
	return storage.Config{
		Provider: provider, Enabled: r.Enabled, AutoUpload: r.AutoUploadEnabled(),
		RetentionDays: retention, Keep: r.Keep, MaxBytes: maxBytes,
		Local: storage.LocalConfig{Root: localRoot, Prefix: prefix(r.Local.Prefix, "remote")},
		S3: storage.S3Config{
			Endpoint: r.S3.Endpoint, Region: r.S3.Region, Bucket: r.S3.Bucket,
			AccessKey: r.S3.AccessKey, SecretKey: r.S3.SecretKey,
			PathStyle: r.S3.PathStyle, Prefix: prefix(r.S3.Prefix, "saopanel"),
		},
		WebDAV: storage.WebDAVConfig{
			BaseURL: r.WebDAV.BaseURL, Username: r.WebDAV.Username,
			Password: r.WebDAV.Password, Prefix: prefix(r.WebDAV.Prefix, "saopanel"),
		},
		Rclone: storage.RcloneConfig{
			RCURL:    prefix(r.Rclone.RCURL, storage.DefaultRcloneRCURL),
			Username: r.Rclone.Username, Password: r.Rclone.Password,
			Remote: r.Rclone.Remote, Prefix: prefix(r.Rclone.Prefix, "saopanel"),
		},
	}
}

// Validate defers a missing local root to the composition root, which knows the
// installation directory. S3/WebDAV/rclone settings are checked here.
func (r RemoteBackup) Validate(defaultLocalDir string) error {
	if !r.Enabled {
		return nil
	}
	cfg := r.StorageConfig(defaultLocalDir)
	if strings.EqualFold(cfg.Provider, "local") && strings.TrimSpace(cfg.Local.Root) == "" {
		return nil
	}
	return cfg.Validate()
}

// RemoteBackupView is the secret-free projection the settings API returns.
// It names the endpoints only by host; access keys, secret keys and WebDAV
// passwords are reduced to booleans.
type RemoteBackupView struct {
	Provider   string           `json:"provider"`
	Enabled    bool             `json:"enabled"`
	AutoUpload bool             `json:"auto_upload"`
	Retention  int              `json:"retention"`
	Keep       int              `json:"keep"`
	MaxBytes   int64            `json:"max_bytes"`
	Configured bool             `json:"configured"`
	Local      RemoteLocalView  `json:"local"`
	S3         RemoteS3View     `json:"s3"`
	WebDAV     RemoteWebDAVView `json:"webdav"`
	Rclone     RemoteRcloneView `json:"rclone"`
}

type RemoteLocalView struct {
	Root   string `json:"root"`
	Prefix string `json:"prefix"`
}

type RemoteS3View struct {
	EndpointHost string `json:"endpoint_host"`
	Region       string `json:"region"`
	Bucket       string `json:"bucket"`
	PathStyle    bool   `json:"path_style"`
	Prefix       string `json:"prefix"`
	AccessKeySet bool   `json:"access_key_set"`
	SecretKeySet bool   `json:"secret_key_set"`
}

type RemoteWebDAVView struct {
	EndpointHost string `json:"endpoint_host"`
	Username     string `json:"username"`
	Prefix       string `json:"prefix"`
	PasswordSet  bool   `json:"password_set"`
}

// RemoteBackupLocalDir is the default local adapter root for one data dir.
func RemoteBackupLocalDir(dataDir string) string {
	if strings.TrimSpace(dataDir) == "" {
		return ""
	}
	return filepath.Join(dataDir, "state", "backups", "remote")
}

// ReadRemoteBackup reads the persisted backup.remote block without applying
// environment overrides. It also returns data_dir so the caller can resolve
// the default local root for validation and display.
func ReadRemoteBackup(path string) (RemoteBackup, string, error) {
	cfg, err := loadFile(path)
	if err != nil {
		return RemoteBackup{}, "", err
	}
	return cfg.Backup.Remote, cfg.DataDir, nil
}

// NormalizeRemoteBackup trims every user-editable string and lowercases the
// provider name. Secret values are preserved verbatim.
func NormalizeRemoteBackup(r RemoteBackup) RemoteBackup {
	r.normalize()
	return r
}

// View projects the resolved configuration without secrets.
func (r RemoteBackup) View(dataDir string) RemoteBackupView {
	cfg := r.StorageConfig(RemoteBackupLocalDir(dataDir))
	status := cfg.Status()
	return RemoteBackupView{
		Provider:   cfg.Provider,
		Enabled:    status.Enabled,
		AutoUpload: status.AutoUpload,
		Retention:  status.Retention,
		Keep:       status.Keep,
		MaxBytes:   status.MaxBytes,
		Configured: status.Configured,
		Local: RemoteLocalView{
			Root:   cfg.Local.Root,
			Prefix: cfg.Local.Prefix,
		},
		S3: RemoteS3View{
			EndpointHost: remoteEndpointHost(cfg.S3.Endpoint),
			Region:       cfg.S3.Region,
			Bucket:       cfg.S3.Bucket,
			PathStyle:    cfg.S3.PathStyle,
			Prefix:       cfg.S3.Prefix,
			AccessKeySet: strings.TrimSpace(cfg.S3.AccessKey) != "",
			SecretKeySet: strings.TrimSpace(cfg.S3.SecretKey) != "",
		},
		WebDAV: RemoteWebDAVView{
			EndpointHost: remoteEndpointHost(cfg.WebDAV.BaseURL),
			Username:     cfg.WebDAV.Username,
			Prefix:       cfg.WebDAV.Prefix,
			PasswordSet:  strings.TrimSpace(cfg.WebDAV.Password) != "",
		},
		Rclone: RemoteRcloneView{
			RCURLHost:   remoteEndpointHost(cfg.Rclone.RCURL),
			Remote:      cfg.Rclone.Remote,
			Prefix:      cfg.Rclone.Prefix,
			UsernameSet: strings.TrimSpace(cfg.Rclone.Username) != "",
			PasswordSet: strings.TrimSpace(cfg.Rclone.Password) != "",
		},
	}
}

// ValidateRemoteBackup applies range, provider and URL checks before a save.
// Selected-provider requirements are delegated to storage.Config.Validate.
func ValidateRemoteBackup(r RemoteBackup, dataDir string) error {
	r = NormalizeRemoteBackup(r)
	switch r.Provider {
	case "local", "s3", "webdav", "rclone":
	default:
		return fmt.Errorf("provider must be one of local, s3, webdav, rclone")
	}
	if r.Retention < 0 || r.Retention > 3650 {
		return fmt.Errorf("retention must be between 0 and 3650 days")
	}
	if r.Keep < 0 || r.Keep > 1000 {
		return fmt.Errorf("keep must be between 0 and 1000")
	}
	if r.MaxBytes < 0 || r.MaxBytes > 1<<40 {
		return fmt.Errorf("max_bytes must be between 0 and 1 TiB")
	}
	for name, raw := range map[string]string{
		"s3.endpoint":     r.S3.Endpoint,
		"webdav.base_url": r.WebDAV.BaseURL,
		"rclone.rc_url":   r.Rclone.RCURL,
	} {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		if _, err := validateRemoteEndpoint(raw); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return r.StorageConfig(RemoteBackupLocalDir(dataDir)).Validate()
}

// SaveRemoteBackup writes only the backup.remote keys. Comments and unrelated
// keys in panel.yaml survive because this edits the YAML node tree.
func SaveRemoteBackup(path string, r RemoteBackup) error {
	r = NormalizeRemoteBackup(r)
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var doc yaml.Node
	if len(raw) > 0 {
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
	}
	if doc.Kind == 0 {
		doc.Kind = yaml.DocumentNode
		doc.Content = []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return fmt.Errorf("%s: unexpected YAML document shape", path)
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return fmt.Errorf("%s: top level must be a mapping", path)
	}
	setRemoteBackupNodes(root, r)
	return writeYAMLDocument(path, &doc)
}

func setRemoteBackupNodes(root *yaml.Node, r RemoteBackup) {
	set := func(keys []string, node *yaml.Node) {
		setNested(root, append([]string{"backup", "remote"}, keys...), node)
	}
	set([]string{"provider"}, strNode(r.Provider))
	set([]string{"enabled"}, boolNode(r.Enabled))
	set([]string{"auto_upload"}, boolNode(r.AutoUploadEnabled()))
	set([]string{"retention"}, intNode(r.Retention))
	set([]string{"keep"}, intNode(r.Keep))
	set([]string{"max_bytes"}, int64Node(r.MaxBytes))
	set([]string{"local", "root"}, strNode(r.Local.Root))
	set([]string{"local", "prefix"}, strNode(r.Local.Prefix))
	set([]string{"s3", "endpoint"}, strNode(r.S3.Endpoint))
	set([]string{"s3", "region"}, strNode(r.S3.Region))
	set([]string{"s3", "bucket"}, strNode(r.S3.Bucket))
	set([]string{"s3", "access_key"}, strNode(r.S3.AccessKey))
	set([]string{"s3", "secret_key"}, strNode(r.S3.SecretKey))
	set([]string{"s3", "path_style"}, boolNode(r.S3.PathStyle))
	set([]string{"s3", "prefix"}, strNode(r.S3.Prefix))
	set([]string{"webdav", "base_url"}, strNode(r.WebDAV.BaseURL))
	set([]string{"webdav", "username"}, strNode(r.WebDAV.Username))
	set([]string{"webdav", "password"}, strNode(r.WebDAV.Password))
	set([]string{"webdav", "prefix"}, strNode(r.WebDAV.Prefix))
	set([]string{"rclone", "rc_url"}, strNode(r.Rclone.RCURL))
	set([]string{"rclone", "username"}, strNode(r.Rclone.Username))
	set([]string{"rclone", "password"}, strNode(r.Rclone.Password))
	set([]string{"rclone", "remote"}, strNode(r.Rclone.Remote))
	set([]string{"rclone", "prefix"}, strNode(r.Rclone.Prefix))
}

func (c *Config) applyBackupEnv(lookup func(string) (string, bool)) {
	r := &c.Backup.Remote
	overrideString(lookup, "SAOPANEL_BACKUP_REMOTE_PROVIDER", &r.Provider)
	overrideBool(lookup, "SAOPANEL_BACKUP_REMOTE_ENABLED", &r.Enabled)
	overrideBoolPtr(lookup, "SAOPANEL_BACKUP_AUTO_UPLOAD", &r.AutoUpload)
	overrideInt(lookup, "SAOPANEL_BACKUP_RETENTION", &r.Retention)
	overrideInt(lookup, "SAOPANEL_BACKUP_KEEP", &r.Keep)
	overrideInt64(lookup, "SAOPANEL_BACKUP_MAX_BYTES", &r.MaxBytes)
	overrideString(lookup, "SAOPANEL_BACKUP_LOCAL_ROOT", &r.Local.Root)
	overrideString(lookup, "SAOPANEL_BACKUP_LOCAL_PREFIX", &r.Local.Prefix)
	overrideString(lookup, "SAOPANEL_BACKUP_S3_ENDPOINT", &r.S3.Endpoint)
	overrideString(lookup, "SAOPANEL_BACKUP_S3_REGION", &r.S3.Region)
	overrideString(lookup, "SAOPANEL_BACKUP_S3_BUCKET", &r.S3.Bucket)
	overrideString(lookup, "SAOPANEL_BACKUP_S3_ACCESS_KEY", &r.S3.AccessKey)
	overrideString(lookup, "SAOPANEL_BACKUP_S3_SECRET_KEY", &r.S3.SecretKey)
	overrideBool(lookup, "SAOPANEL_BACKUP_S3_PATH_STYLE", &r.S3.PathStyle)
	overrideString(lookup, "SAOPANEL_BACKUP_S3_PREFIX", &r.S3.Prefix)
	overrideString(lookup, "SAOPANEL_BACKUP_WEBDAV_BASE_URL", &r.WebDAV.BaseURL)
	overrideString(lookup, "SAOPANEL_BACKUP_WEBDAV_USERNAME", &r.WebDAV.Username)
	overrideString(lookup, "SAOPANEL_BACKUP_WEBDAV_PASSWORD", &r.WebDAV.Password)
	overrideString(lookup, "SAOPANEL_BACKUP_WEBDAV_PREFIX", &r.WebDAV.Prefix)
	overrideString(lookup, "SAOPANEL_BACKUP_RCLONE_RC_URL", &r.Rclone.RCURL)
	overrideString(lookup, "SAOPANEL_BACKUP_RCLONE_USERNAME", &r.Rclone.Username)
	overrideString(lookup, "SAOPANEL_BACKUP_RCLONE_PASSWORD", &r.Rclone.Password)
	overrideString(lookup, "SAOPANEL_BACKUP_RCLONE_REMOTE", &r.Rclone.Remote)
	overrideString(lookup, "SAOPANEL_BACKUP_RCLONE_PREFIX", &r.Rclone.Prefix)
}

func overrideString(lookup func(string) (string, bool), key string, dst *string) {
	if v, ok := lookup(key); ok {
		if v = strings.TrimSpace(v); v != "" {
			*dst = v
		}
	}
}

func overrideInt64(lookup func(string) (string, bool), key string, dst *int64) {
	raw, ok := lookup(key)
	if !ok {
		return
	}
	n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err == nil && n > 0 {
		*dst = n
	}
}
