package settings

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/config"
)

func TestRemoteBackupRcloneSecretsAreWriteOnly(t *testing.T) {
	root := t.TempDir()
	body := `data_dir: ` + filepath.ToSlash(root) + `
backup:
  remote:
    provider: rclone
    enabled: true
    rclone:
      rc_url: http://127.0.0.1:5572
      username: operator
      password: RCLONE_SECRET
      remote: s3:bucket/panel
      prefix: saopanel
`
	h, path := remoteSettingsHarness(t, body)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodGet, "/backup/remote", "", true))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d (%s)", rec.Code, rec.Body.String())
	}
	for _, secret := range []string{"RCLONE_SECRET", "operator"} {
		if strings.Contains(rec.Body.String(), secret) {
			t.Fatalf("GET leaked %s: %s", secret, rec.Body.String())
		}
	}
	var view struct {
		Rclone struct {
			RCURLHost   string `json:"rc_url_host"`
			Remote      string `json:"remote"`
			Prefix      string `json:"prefix"`
			UsernameSet bool   `json:"username_set"`
			PasswordSet bool   `json:"password_set"`
		} `json:"rclone"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Rclone.Remote != "s3:bucket/panel" || !view.Rclone.UsernameSet ||
		!view.Rclone.PasswordSet || view.Rclone.RCURLHost == "" {
		t.Fatalf("view=%+v", view)
	}
	putRclonePreservesSecrets(t, h, path)
}

func putRclonePreservesSecrets(t *testing.T, h http.Handler, path string) {
	t.Helper()
	req := s3RemoteBody(t)
	req["provider"] = "rclone"
	req["rclone"] = map[string]any{
		"rc_url": "", "username": "", "password": "", "remote": "s3:bucket/panel", "prefix": "changed",
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPut, "/backup/remote", string(mustJSON(t, req)), true))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d (%s)", rec.Code, rec.Body.String())
	}
	remote, _, err := config.ReadRemoteBackup(path)
	if err != nil {
		t.Fatal(err)
	}
	if remote.Rclone.Password != "RCLONE_SECRET" || remote.Rclone.Username != "operator" ||
		remote.Rclone.RCURL != "http://127.0.0.1:5572" || remote.Rclone.Prefix != "changed" {
		t.Fatalf("rclone was not preserved: %+v", remote.Rclone)
	}
}

func TestRemoteBackupRcloneRejectsMaskedPassword(t *testing.T) {
	root := t.TempDir()
	body := `data_dir: ` + filepath.ToSlash(root) + `
backup:
  remote:
    provider: rclone
    enabled: true
    rclone:
      remote: s3:bucket/panel
`
	h, path := remoteSettingsHarness(t, body)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	req := s3RemoteBody(t)
	req["provider"] = "rclone"
	req["rclone"] = map[string]any{
		"rc_url": "", "username": "u", "password": "********",
		"remote": "s3:bucket/panel", "prefix": "saopanel",
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPut, "/backup/remote", string(mustJSON(t, req)), true))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("masked password = %d, want 422 (%s)", rec.Code, rec.Body.String())
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("rejected request modified the file")
	}
}
