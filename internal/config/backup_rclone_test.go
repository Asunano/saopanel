package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackupRcloneYAMLAndStatus(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "panel.yaml")
	body := `backup:
  remote:
    provider: rclone
    enabled: true
    rclone:
      rc_url: https://rclone.example.test:5572/rclone
      username: operator
      password: SECRET
      remote: s3:backup-bucket/panel
      prefix: saopanel
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	r := cfg.Backup.Remote
	if r.Provider != "rclone" || !r.Enabled || r.Rclone.Remote != "s3:backup-bucket/panel" {
		t.Fatalf("remote=%+v", r)
	}
	view := r.View(dir)
	if !view.Configured || view.Provider != "rclone" || view.Rclone.Remote != "s3:backup-bucket/panel" ||
		!view.Rclone.UsernameSet || !view.Rclone.PasswordSet {
		t.Fatalf("view=%+v", view)
	}
	if strings.Contains(view.Rclone.RCURLHost, "SECRET") {
		t.Fatal("secret leaked into view")
	}
}

func TestBackupRcloneEnvAndDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "panel.yaml")
	body := `backup:
  remote:
    provider: rclone
    enabled: true
    rclone:
      remote: remote:base
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SAOPANEL_BACKUP_RCLONE_RC_URL", "http://127.0.0.1:5572")
	t.Setenv("SAOPANEL_BACKUP_RCLONE_USERNAME", "envuser")
	t.Setenv("SAOPANEL_BACKUP_RCLONE_PASSWORD", "envpass")
	t.Setenv("SAOPANEL_BACKUP_RCLONE_PREFIX", "env-prefix")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Backup.Remote.Rclone.Username != "envuser" ||
		cfg.Backup.Remote.Rclone.Prefix != "env-prefix" {
		t.Fatalf("rclone env=%+v", cfg.Backup.Remote.Rclone)
	}
	sc := cfg.Backup.Remote.StorageConfig(dir)
	if sc.Rclone.RCURL != "http://127.0.0.1:5572" || sc.Rclone.Prefix != "env-prefix" {
		t.Fatalf("storage rclone=%+v", sc.Rclone)
	}
}

func TestBackupRcloneRejectsUnsafeConfig(t *testing.T) {
	cases := []string{
		`backup:
  remote:
    provider: rclone
    enabled: true
    rclone:
      rc_url: http://example.com:5572
      remote: remote:base
`,
		`backup:
  remote:
    provider: rclone
    enabled: true
    rclone:
      remote: s3:../escape
`,
		`backup:
  remote:
    provider: rclone
    enabled: true
    rclone:
      remote: no-colon
`,
	}
	for i, body := range cases {
		path := filepath.Join(t.TempDir(), "panel.yaml")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Fatalf("case %d accepted", i)
		}
	}
}
