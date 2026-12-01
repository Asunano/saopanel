package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBackupRemoteYAMLAndDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "panel.yaml")
	body := `backup:
  remote:
    provider: s3
    enabled: true
    retention: 14
    s3:
      endpoint: https://s3.example.test
      region: ap-east-1
      bucket: backups
      access_key: AKIA
      secret_key: SECRET
      path_style: true
      prefix: panel
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	r := cfg.Backup.Remote
	if r.Provider != "s3" || !r.Enabled || r.Retention != 14 || !r.S3.PathStyle {
		t.Fatalf("remote=%+v", r)
	}
	sc := r.StorageConfig(filepath.Join(dir, "local"))
	if !sc.AutoUpload || sc.S3.Prefix != "panel" || sc.MaxBytes == 0 {
		t.Fatalf("storage=%+v", sc)
	}
	if !sc.Status().Configured {
		t.Fatalf("status not configured: %+v", sc.Status())
	}
}

func TestBackupRemoteEnvAndExplicitAutoUpload(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "panel.yaml")
	body := `backup:
  remote:
    provider: local
    enabled: true
    auto_upload: false
    local:
      root: ` + filepath.ToSlash(filepath.Join(dir, "remote")) + `
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SAOPANEL_BACKUP_LOCAL_PREFIX", "env-prefix")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Backup.Remote.AutoUploadEnabled() {
		t.Fatal("explicit auto_upload=false ignored")
	}
	if cfg.Backup.Remote.Local.Prefix != "env-prefix" {
		t.Fatalf("prefix=%q", cfg.Backup.Remote.Local.Prefix)
	}
}

func TestBackupRemoteRejectsInsecureEndpoint(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "panel.yaml")
	body := `backup:
  remote:
    provider: webdav
    enabled: true
    webdav:
      base_url: http://example.com/dav
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("plain http webdav endpoint accepted")
	}
}
