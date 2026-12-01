package settings

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/config"
)

func remoteSettingsHarness(t *testing.T, body string) (http.Handler, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "panel.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	m := New(Deps{
		ConfigPath: path,
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	return m.HTTP(), path
}

func s3RemoteBody(t *testing.T) map[string]any {
	t.Helper()
	return map[string]any{
		"provider": "s3", "enabled": true, "auto_upload": true,
		"retention": 30, "keep": 7, "max_bytes": int64(64 << 30),
		"local": map[string]any{"root": "", "prefix": "remote"},
		"s3": map[string]any{
			"endpoint": "", "region": "us-east-1", "bucket": "new-bucket",
			"access_key": "", "secret_key": "", "path_style": true, "prefix": "panel",
		},
		"webdav": map[string]any{"base_url": "", "username": "", "password": "", "prefix": "saopanel"},
		"rclone": map[string]any{
			"rc_url": "", "username": "", "password": "", "remote": "", "prefix": "saopanel",
		},
	}
}

func TestRemoteBackupGetHidesSecretsAndPutKeepsThem(t *testing.T) {
	root := t.TempDir()
	body := `# keep backup comment
data_dir: ` + filepath.ToSlash(root) + `
backup:
  remote:
    provider: s3
    enabled: true
    auto_upload: true
    retention: 14
    keep: 7
    max_bytes: 68719476736
    s3:
      endpoint: https://s3.example.test
      region: us-east-1
      bucket: old-bucket
      access_key: AKIAINITIAL
      secret_key: SECRETINITIAL
      path_style: true
      prefix: panel
`
	h, path := remoteSettingsHarness(t, body)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodGet, "/backup/remote", "", true))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d (%s)", rec.Code, rec.Body.String())
	}
	for _, secret := range []string{"AKIAINITIAL", "SECRETINITIAL"} {
		if strings.Contains(rec.Body.String(), secret) {
			t.Fatalf("GET leaked %s: %s", secret, rec.Body.String())
		}
	}
	var view config.RemoteBackupView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Provider != "s3" || !view.Configured || view.S3.EndpointHost != "s3.example.test" ||
		!view.S3.AccessKeySet || !view.S3.SecretKeySet {
		t.Fatalf("view = %+v", view)
	}

	putPreservesRemoteSecrets(t, h, path)
}

func putPreservesRemoteSecrets(t *testing.T, h http.Handler, path string) {
	t.Helper()
	req := s3RemoteBody(t)
	req["retention"] = 21
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPut, "/backup/remote", string(mustJSON(t, req)), true))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d (%s)", rec.Code, rec.Body.String())
	}
	var saved remoteBackupResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if !saved.RestartRequired || saved.Retention != 21 || saved.S3.Bucket != "new-bucket" {
		t.Fatalf("saved = %+v", saved)
	}
	remote, _, err := config.ReadRemoteBackup(path)
	if err != nil {
		t.Fatal(err)
	}
	if remote.S3.AccessKey != "AKIAINITIAL" || remote.S3.SecretKey != "SECRETINITIAL" ||
		remote.S3.Endpoint != "https://s3.example.test" || remote.Retention != 21 {
		t.Fatalf("secret/endpoint was not preserved: %+v", remote.S3)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "# keep backup comment") {
		t.Fatal("comment was not preserved")
	}
}

func TestRemoteBackupPutRejectsMaskedSecretsAndInvalidFields(t *testing.T) {
	root := t.TempDir()
	body := `data_dir: ` + filepath.ToSlash(root) + `
backup:
  remote:
    provider: s3
    enabled: true
    s3:
      endpoint: https://s3.example.test
      region: us-east-1
      bucket: old-bucket
      access_key: AKIAINITIAL
      secret_key: SECRETINITIAL
      path_style: true
      prefix: panel
`
	h, path := remoteSettingsHarness(t, body)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	masked := s3RemoteBody(t)
	masked["s3"].(map[string]any)["secret_key"] = "********"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPut, "/backup/remote", string(mustJSON(t, masked)), true))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("masked secret = %d, want 422 (%s)", rec.Code, rec.Body.String())
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("rejected request modified the file")
	}

	invalidURL := s3RemoteBody(t)
	invalidURL["s3"].(map[string]any)["endpoint"] = "http://example.com"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPut, "/backup/remote", string(mustJSON(t, invalidURL)), true))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("http endpoint = %d, want 422", rec.Code)
	}
	invalidRange := s3RemoteBody(t)
	invalidRange["retention"] = 3651
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPut, "/backup/remote", string(mustJSON(t, invalidRange)), true))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("retention = %d, want 422", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPut, "/backup/remote",
		`{"provider":"local","surprise":1}`, true))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d, want 400", rec.Code)
	}
}

func TestRemoteBackupWebDAVPasswordIsWriteOnly(t *testing.T) {
	root := t.TempDir()
	body := `data_dir: ` + filepath.ToSlash(root) + `
backup:
  remote:
    provider: webdav
    enabled: true
    webdav:
      base_url: https://dav.example.test/files/panel
      username: operator
      password: OLDPASSWORD
      prefix: panel
`
	h, path := remoteSettingsHarness(t, body)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodGet, "/backup/remote", "", true))
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "OLDPASSWORD") {
		t.Fatalf("GET = %d (%s)", rec.Code, rec.Body.String())
	}
	req := s3RemoteBody(t)
	req["provider"] = "webdav"
	req["webdav"] = map[string]any{
		"base_url": "", "username": "operator", "password": "", "prefix": "panel",
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPut, "/backup/remote", string(mustJSON(t, req)), true))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d (%s)", rec.Code, rec.Body.String())
	}
	remote, _, err := config.ReadRemoteBackup(path)
	if err != nil || remote.WebDAV.Password != "OLDPASSWORD" {
		t.Fatalf("password was not preserved: %+v err=%v", remote.WebDAV, err)
	}
	req["webdav"].(map[string]any)["password"] = "••••••"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPut, "/backup/remote", string(mustJSON(t, req)), true))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("masked password = %d, want 422", rec.Code)
	}
}

func TestRemoteBackupTestAndObjectsUseTheLocalProvider(t *testing.T) {
	root := t.TempDir()
	remoteRoot := filepath.Join(root, "remote")
	siteDir := filepath.Join(remoteRoot, "panel", "site")
	if err := os.MkdirAll(siteDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.tar.gz", "b.tar.gz"} {
		if err := os.WriteFile(filepath.Join(siteDir, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	body := `data_dir: ` + filepath.ToSlash(root) + `
backup:
  remote:
    provider: local
    enabled: true
    local:
      root: ` + filepath.ToSlash(remoteRoot) + `
      prefix: panel
`
	h, _ := remoteSettingsHarness(t, body)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPost, "/backup/remote/test", "", true))
	if rec.Code != http.StatusOK {
		t.Fatalf("test connection = %d (%s)", rec.Code, rec.Body.String())
	}
	entries, err := os.ReadDir(filepath.Join(remoteRoot, "panel", "test"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("probe file was not removed: %v", entries)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodGet, "/backup/remote/objects?prefix=site/&limit=1", "", true))
	if rec.Code != http.StatusOK {
		t.Fatalf("objects = %d (%s)", rec.Code, rec.Body.String())
	}
	var list remoteObjectList
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.Prefix != "site/" || list.Count != 1 || list.Total != 2 || !list.Truncated {
		t.Fatalf("list = %+v", list)
	}

	for _, path := range []string{
		"/backup/remote/objects?prefix=other/",
		"/backup/remote/objects?prefix=../",
		"/backup/remote/objects?limit=201",
	} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, request(http.MethodGet, path, "", true))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s = %d, want 422", path, rec.Code)
		}
	}
}

func TestRemoteBackupEndpointsRequireAdmin(t *testing.T) {
	body := `data_dir: ` + filepath.ToSlash(t.TempDir()) + `
backup:
  remote:
    provider: local
    enabled: false
`
	h, _ := remoteSettingsHarness(t, body)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/backup/remote"},
		{http.MethodPut, "/backup/remote"},
		{http.MethodPost, "/backup/remote/test"},
		{http.MethodGet, "/backup/remote/objects?prefix=site/"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, request(tc.method, tc.path, "{}", false))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s = %d, want 403", tc.method, tc.path, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPost, "/backup/remote/test", "", true))
	if rec.Code != http.StatusConflict {
		t.Fatalf("disabled test = %d, want 409 (%s)", rec.Code, rec.Body.String())
	}
}
