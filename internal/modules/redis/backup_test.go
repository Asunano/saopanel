package redis

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/approval"
	"saopanel/internal/redisctl"
	"saopanel/pkg/protocol"
)

func seedRedisBackup(t *testing.T, dataDir, name, content string) string {
	t.Helper()
	dir := redisctl.BackupDir(dataDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRedisBackupListAndDownloadAreLocal(t *testing.T) {
	dataDir := t.TempDir()
	name := "redis-20261129-120000.rdb"
	seedRedisBackup(t, dataDir, name, "REDIS0011-payload")
	seedRedisBackup(t, dataDir, "notes.txt", "ignore me")
	m := New(Deps{DataDir: dataDir})

	rec := serveRedis(t, m, redisRequest(http.MethodGet, "/backups", "", true))
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d %s", rec.Code, rec.Body.String())
	}
	var list protocol.RedisBackupList
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.Count != 1 || list.Backups[0].Name != name || list.Backups[0].Size == 0 {
		t.Fatalf("list = %+v", list)
	}

	rec = serveRedis(t, m, redisRequest(http.MethodGet, "/backups/"+name, "", true))
	if rec.Code != http.StatusOK || rec.Body.String() != "REDIS0011-payload" {
		t.Fatalf("download = %d %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.Contains(got, "attachment") ||
		!strings.Contains(got, name) {
		t.Fatalf("Content-Disposition = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
}

func TestRedisBackupDownloadRefusesTraversalSymlinkAndMissing(t *testing.T) {
	dataDir := t.TempDir()
	name := "redis-20261129-120000.rdb"
	target := seedRedisBackup(t, dataDir, name, "REDIS0011")
	m := New(Deps{DataDir: dataDir})

	req := redisRequest(http.MethodGet, "/backups/escape", "", true)
	req.SetPathValue("name", "../escape.rdb")
	rec := httptest.NewRecorder()
	m.handleDownload(rec, req)
	if rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Body.String(), protocol.CodeRedisBackupInvalid) {
		t.Fatalf("traversal = %d %s", rec.Code, rec.Body.String())
	}

	rec = serveRedis(t, m, redisRequest(http.MethodGet,
		"/backups/redis-20261129-120001.rdb", "", true))
	if rec.Code != http.StatusNotFound ||
		!strings.Contains(rec.Body.String(), protocol.CodeRedisBackupNotFound) {
		t.Fatalf("missing = %d %s", rec.Code, rec.Body.String())
	}

	link := filepath.Join(redisctl.BackupDir(dataDir), "redis-20261129-120002.rdb")
	if err := os.Symlink(target, link); err != nil {
		t.Logf("symlink unavailable: %v", err)
		return
	}
	rec = serveRedis(t, m, redisRequest(http.MethodGet,
		"/backups/redis-20261129-120002.rdb", "", true))
	if rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Body.String(), protocol.CodeRedisBackupInvalid) {
		t.Fatalf("symlink = %d %s", rec.Code, rec.Body.String())
	}
}

func TestRedisCreateBackupHTTP(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	agent := &fakeRedisAgent{reply: func(req protocol.RedisManageRequest) (any, error) {
		if req.Action != protocol.RedisActionBackup {
			return nil, &redisCodedError{code: protocol.CodeRedisUnsupported}
		}
		return protocol.RedisBackup{
			Name: "redis-20261129-120000.rdb", Size: 9, SHA256: strings.Repeat("a", 64),
			CreatedAt: now,
		}, nil
	}}
	m := New(Deps{DataDir: t.TempDir()})
	m.SetAgent(agent)
	rec := serveRedis(t, m, redisRequest(http.MethodPost, "/backups", "{}", true))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "redis-20261129-120000.rdb") {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	if len(agent.requests) != 1 || agent.requests[0].Action != protocol.RedisActionBackup {
		t.Fatalf("requests = %+v", agent.requests)
	}
	rec = serveRedis(t, m, redisRequest(http.MethodPost, "/backups",
		`{"path":"/tmp/x"}`, true))
	if rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Body.String(), protocol.CodeRedisRequestInvalid) {
		t.Fatalf("unknown field = %d %s", rec.Code, rec.Body.String())
	}
	if len(agent.requests) != 1 {
		t.Fatal("invalid backup request reached agent")
	}
}

func TestRedisBackupListWithAdminContextOnly(t *testing.T) {
	dataDir := t.TempDir()
	seedRedisBackup(t, dataDir, "redis-20261129-120000.rdb", "REDIS0011")
	m := New(Deps{DataDir: dataDir})
	req := httptest.NewRequest(http.MethodGet, "/backups", nil)
	req = req.WithContext(approval.WithRole(req.Context(), "admin"))
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d %s", rec.Code, rec.Body.String())
	}
}

func TestRedisModuleUsesDepsDataDirForResources(t *testing.T) {
	root := t.TempDir()
	m := New(Deps{DataDir: root})
	roots := m.Resources().Roots
	if len(roots) != 1 || roots[0] != root {
		t.Fatalf("resources = %+v, want %q", roots, root)
	}
}
