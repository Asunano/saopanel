package agentcore

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/redisctl"
	"saopanel/pkg/protocol"
)

func TestAPIRedisBackupListAndCreate(t *testing.T) {
	created := time.Date(2026, 12, 1, 2, 3, 4, 0, time.UTC)
	mgr := &apiRedisManager{
		backups: protocol.RedisBackupList{Backups: []protocol.RedisBackup{
			{Name: "redis-20261201-020304.rdb", Size: 12, CreatedAt: created},
		}, Count: 1},
		backup: protocol.RedisBackup{
			Name: "redis-20261201-020304.rdb", Size: 16, SHA256: "abc", CreatedAt: created,
		},
	}
	s := newRedisTestServer(t, mgr)

	rec := apiGet(t, s, apiPathRedisBackups+"?conn=conn_1", nil)
	if rec.Code != http.StatusOK || mgr.conn != "conn_1" {
		t.Fatalf("list = %d conn %q (%s)", rec.Code, mgr.conn, rec.Body)
	}
	list := dataAs[protocol.RedisBackupList](t, envelopeOf(t, rec))
	if list.Count != 1 || len(list.Backups) != 1 || list.Backups[0].Name != "redis-20261201-020304.rdb" {
		t.Fatalf("list payload = %+v", list)
	}

	for _, body := range []string{"", `{}`, ` { } `} {
		mgr.calls = 0
		mgr.backupDL = time.Time{}
		rec = redisJSONCall(t, s, http.MethodPost, apiPathRedisBackups, body)
		if rec.Code != http.StatusOK {
			t.Fatalf("create %q = %d (%s)", body, rec.Code, rec.Body)
		}
		out := dataAs[protocol.RedisBackupCreateResult](t, envelopeOf(t, rec))
		if out.Backup.Name != mgr.backup.Name || out.Backup.SHA256 != "abc" || out.Backup.Size != 16 {
			t.Fatalf("create payload = %+v", out)
		}
		if mgr.backupDL.Before(time.Now().Add(14*time.Minute)) ||
			mgr.backupDL.After(time.Now().Add(16*time.Minute)) {
			t.Fatalf("backup deadline = %v, want ~15m", mgr.backupDL)
		}
	}

	for _, body := range []string{`{"extra":1}`, `null`, `[]`} {
		mgr.calls = 0
		rec = redisJSONCall(t, s, http.MethodPost, apiPathRedisBackups, body)
		wantAPIError(t, rec, http.StatusUnprocessableEntity, protocol.CodeRedisRequestInvalid)
		if mgr.calls != 0 {
			t.Fatalf("invalid backup body %q reached manager", body)
		}
	}
}

func openBackupFixture(t *testing.T, content string) (*apiRedisManager, *APIServer, string) {
	t.Helper()
	dir := t.TempDir()
	name := "redis-20261201-020304.rdb"
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr := &apiRedisManager{}
	mgr.openFn = func() (*os.File, os.FileInfo, error) {
		file, err := os.Open(path)
		if err != nil {
			return nil, nil, err
		}
		info, err := file.Stat()
		if err != nil {
			_ = file.Close()
			return nil, nil, err
		}
		return file, info, nil
	}
	return mgr, newRedisTestServer(t, mgr), name
}

func TestAPIRedisBackupDownload(t *testing.T) {
	const content = "REDIS0011payload"
	mgr, s, name := openBackupFixture(t, content)
	rec := apiGet(t, s, apiPathRedisBackups+"/"+name+"/download?conn=conn_9", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("download = %d (%s)", rec.Code, rec.Body)
	}
	if mgr.openName != name || mgr.conn != "conn_9" {
		t.Fatalf("open = name %q conn %q", mgr.openName, mgr.conn)
	}
	if rec.Body.String() != content {
		t.Fatalf("body = %q", rec.Body.String())
	}
	for header, want := range map[string]string{
		"Content-Type":           "application/octet-stream",
		"Content-Disposition":    `attachment; filename="` + name + `"`,
		"Cache-Control":          "no-store",
		"Content-Length":         "16",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := rec.Header().Get(header); got != want {
			t.Fatalf("%s = %q, want %q", header, got, want)
		}
	}

	// HEAD answers metadata without a body.
	rec = apiDo(t, s, http.MethodHead, apiPathRedisBackups+"/"+name+"/download", apiTestToken, "")
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 ||
		rec.Header().Get("Content-Length") != "16" {
		t.Fatalf("HEAD = %d len=%d cl=%q", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Length"))
	}

	// A Range slice is served from the same file handle.
	req := apiRangeRequest(t, s, apiPathRedisBackups+"/"+name+"/download", "bytes=0-4")
	if req.Code != http.StatusPartialContent || req.Body.String() != "REDIS" {
		t.Fatalf("range = %d %q", req.Code, req.Body.String())
	}

	// A non-generator name never opens a file.
	mgr.calls = 0
	rec = apiGet(t, s, apiPathRedisBackups+"/bad_name.rdb/download", nil)
	wantAPIError(t, rec, http.StatusUnprocessableEntity, protocol.CodeRedisBackupInvalid)
	if mgr.calls != 0 {
		t.Fatalf("invalid download name reached manager: %d", mgr.calls)
	}
	wantAPIError(t, apiDo(t, s, http.MethodPost, apiPathRedisBackups+"/"+name+"/download",
		apiTestToken, ""), http.StatusMethodNotAllowed, "method_not_allowed")
}

func apiRangeRequest(t *testing.T, s *APIServer, path, rangeValue string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	req.Header.Set("Range", rangeValue)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestAPIRedisBackupDelete(t *testing.T) {
	name := "redis-20261201-020304.rdb"
	mgr := &apiRedisManager{backupResult: protocol.RedisBackupDeleteResult{Deleted: true}}
	s := newRedisTestServer(t, mgr)

	rec := apiDo(t, s, http.MethodDelete,
		apiPathRedisBackups+"/"+name+"?confirm="+name+"&conn=conn_2", apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[protocol.RedisBackupDeleteResult](t, envelopeOf(t, rec))
	if !out.Deleted || mgr.backupName != name || mgr.backupConf != name || mgr.conn != "conn_2" {
		t.Fatalf("delete payload = %+v manager = %q/%q/%q", out, mgr.backupName, mgr.backupConf, mgr.conn)
	}

	mgr.calls = 0
	wantAPIError(t, apiDo(t, s, http.MethodDelete,
		apiPathRedisBackups+"/"+name+"?confirm=other", apiTestToken, ""),
		http.StatusUnprocessableEntity, protocol.CodeRedisConfirmInvalid)
	wantAPIError(t, apiDo(t, s, http.MethodDelete,
		apiPathRedisBackups+"/"+name, apiTestToken, ""),
		http.StatusUnprocessableEntity, protocol.CodeRedisConfirmInvalid)
	wantAPIError(t, apiDo(t, s, http.MethodDelete,
		apiPathRedisBackups+"/bad_name.rdb?confirm=bad_name.rdb", apiTestToken, ""),
		http.StatusUnprocessableEntity, protocol.CodeRedisBackupInvalid)
	if mgr.calls != 0 {
		t.Fatalf("invalid delete reached manager: %d", mgr.calls)
	}
	wantAPIError(t, apiDo(t, s, http.MethodGet, apiPathRedisBackups+"/"+name, apiTestToken, ""),
		http.StatusMethodNotAllowed, "method_not_allowed")
}

func TestAPIRedisBackupErrorsAndUnavailable(t *testing.T) {
	name := "redis-20261201-020304.rdb"
	mgr := &apiRedisManager{err: redisctl.Coded(protocol.CodeRedisBackupNotFound, "missing")}
	s := newRedisTestServer(t, mgr)
	wantAPIError(t, apiDo(t, s, http.MethodDelete,
		apiPathRedisBackups+"/"+name+"?confirm="+name, apiTestToken, ""),
		http.StatusNotFound, protocol.CodeRedisBackupNotFound)
	wantAPIError(t, apiGet(t, s, apiPathRedisBackups+"/"+name+"/download", nil),
		http.StatusNotFound, protocol.CodeRedisBackupNotFound)

	mgr.err = redisctl.Coded(protocol.CodeRedisBackupFailed, "failed")
	wantAPIError(t, apiGet(t, s, apiPathRedisBackups, nil),
		http.StatusBadGateway, protocol.CodeRedisBackupFailed)

	s = newRedisTestServer(t, nil)
	wantAPIError(t, apiGet(t, s, apiPathRedisBackups, nil),
		http.StatusServiceUnavailable, protocol.CodeRedisUnavailable)
	wantAPIError(t, redisJSONCall(t, s, http.MethodPost, apiPathRedisBackups, `{}`),
		http.StatusServiceUnavailable, protocol.CodeRedisUnavailable)
}
