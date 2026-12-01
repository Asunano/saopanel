package agentcore

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/redisctl"
	"saopanel/pkg/protocol"
)

type redisTestError struct{ code string }

func (e *redisTestError) Error() string { return "test failure" }
func (e *redisTestError) Code() string  { return e.code }

type fakeRedisManager struct {
	calls int
	err   error
}

func (f *fakeRedisManager) Status(context.Context) (protocol.RedisStatus, error) {
	f.calls++
	return protocol.RedisStatus{Version: "7.2.4"}, f.err
}

func (f *fakeRedisManager) Scan(context.Context, string, string) (protocol.RedisScanResult, error) {
	f.calls++
	return protocol.RedisScanResult{}, f.err
}

func (f *fakeRedisManager) Value(context.Context, string) (protocol.RedisValue, error) {
	f.calls++
	return protocol.RedisValue{}, f.err
}

func (f *fakeRedisManager) Delete(context.Context, string, string) (protocol.RedisDeleteResult, error) {
	f.calls++
	return protocol.RedisDeleteResult{Deleted: true}, f.err
}

func (f *fakeRedisManager) Backup(context.Context) (protocol.RedisBackup, error) {
	f.calls++
	return protocol.RedisBackup{Name: "redis-20261129-120000.rdb"}, f.err
}

func (f *fakeRedisManager) ListBackups(context.Context) (protocol.RedisBackupList, error) {
	f.calls++
	return protocol.RedisBackupList{}, f.err
}

func TestRedisToolNameIsFixed(t *testing.T) {
	a := &Agent{}
	for _, name := range []string{"redis.flushdb", "redis.manage ", "sec.ssh.harden"} {
		if _, ok := a.execRedisTool(context.Background(), "1", &protocol.ToolCall{Tool: name}); ok {
			t.Fatalf("redis tool accepted %q", name)
		}
	}
}

func TestRedisToolStrictDecodeAndUnknownAction(t *testing.T) {
	mgr := &fakeRedisManager{}
	for _, body := range []string{
		`{"action":"status","password":"x"}`,
		`{"action":"status"} {"action":"backup"}`,
		`not-json`,
	} {
		frame, ok := execRedisToolWith(context.Background(), "1", &protocol.ToolCall{
			Tool: protocol.RedisTool, Args: []byte(body),
		}, mgr)
		if !ok || frame.ToolResult == nil || frame.ToolResult.Code != "args_invalid" {
			t.Fatalf("%s = %+v ok=%v", body, frame, ok)
		}
	}
	if mgr.calls != 0 {
		t.Fatalf("invalid request reached manager: %d", mgr.calls)
	}
	frame, ok := execRedisToolWith(context.Background(), "1", &protocol.ToolCall{
		Tool: protocol.RedisTool, Args: []byte(`{"action":"flushall"}`),
	}, mgr)
	if !ok || frame.ToolResult == nil || frame.ToolResult.Code != protocol.CodeRedisUnsupported {
		t.Fatalf("unknown action = %+v ok=%v", frame, ok)
	}
	if mgr.calls != 0 {
		t.Fatalf("unknown action reached manager: %d", mgr.calls)
	}
}

func TestRedisToolStatusAndErrorMapping(t *testing.T) {
	mgr := &fakeRedisManager{}
	frame, ok := execRedisToolWith(context.Background(), "1", &protocol.ToolCall{
		Tool: protocol.RedisTool, Args: []byte(`{"action":"status"}`),
	}, mgr)
	if !ok || frame.ToolResult == nil || !frame.ToolResult.OK {
		t.Fatalf("status = %+v ok=%v", frame, ok)
	}
	var status protocol.RedisStatus
	if err := json.Unmarshal(frame.ToolResult.Data, &status); err != nil || status.Version != "7.2.4" {
		t.Fatalf("status data = %s err=%v", frame.ToolResult.Data, err)
	}

	mgr = &fakeRedisManager{err: &redisTestError{code: protocol.CodeRedisBusy}}
	frame, _ = execRedisToolWith(context.Background(), "1", &protocol.ToolCall{
		Tool: protocol.RedisTool, Args: []byte(`{"action":"backup"}`),
	}, mgr)
	if frame.ToolResult == nil || frame.ToolResult.OK ||
		frame.ToolResult.Code != protocol.CodeRedisBusy {
		t.Fatalf("busy mapping = %+v", frame.ToolResult)
	}
}

func TestAgentRedisUsesProvidedDataDir(t *testing.T) {
	dir := t.TempDir()
	backupDir := redisctl.BackupDir(dir)
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		t.Fatal(err)
	}
	name := "redis-20261129-120000.rdb"
	if err := os.WriteFile(filepath.Join(backupDir, name), []byte("REDIS0011"), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr := newAgentRedis(dir, filepath.Join(dir, "redis.pass"))
	if mgr.dataDir != dir {
		t.Fatalf("manager dataDir = %q, want %q", mgr.dataDir, dir)
	}
	list, err := mgr.ListBackups(context.Background())
	if err != nil || list.Count != 1 || list.Backups[0].Name != name {
		t.Fatalf("list = %+v err = %v", list, err)
	}
}

func TestAgentRedisSecretPath(t *testing.T) {
	mgr := newAgentRedis("/tmp/root", "")
	want := filepath.Join("/tmp/root", "data", "redis", "redis.pass")
	if got := mgr.client.SecretPath(); got != want {
		t.Fatalf("default secret = %q, want %q", got, want)
	}
	if mgr.dataDir != "/tmp/root" {
		t.Fatalf("backup dataDir = %q", mgr.dataDir)
	}
	if got := redisctl.BackupDir(mgr.dataDir); got != "/tmp/root/state/backups/redis" {
		t.Fatalf("backup dir = %q", got)
	}

	explicit := filepath.Join(t.TempDir(), "redis.pass")
	mgr = newAgentRedis("/tmp/root2", explicit)
	if got := mgr.client.SecretPath(); got != explicit {
		t.Fatalf("explicit secret = %q, want %q", got, explicit)
	}
}

func TestAgentRedisManagerUsesRootAndFallsBackToDataDir(t *testing.T) {
	a := &Agent{opts: Options{DataDir: "/opt/saopanel/etc/agent", Root: "/opt/saopanel"}}
	mgr := a.redisManager()
	if mgr.dataDir != "/opt/saopanel" {
		t.Fatalf("dataDir = %q, want /opt/saopanel", mgr.dataDir)
	}
	wantSecret := "/opt/saopanel/data/redis/redis.pass"
	if got := mgr.client.SecretPath(); got != wantSecret {
		t.Fatalf("secret = %q, want %q", got, wantSecret)
	}
	if got := redisctl.BackupDir(mgr.dataDir); got != "/opt/saopanel/state/backups/redis" {
		t.Fatalf("backup dir = %q", got)
	}

	fallbackRoot := filepath.Join(t.TempDir(), "fallback-root")
	mgr = (&Agent{opts: Options{DataDir: fallbackRoot}}).redisManager()
	if mgr.dataDir != fallbackRoot {
		t.Fatalf("fallback dataDir = %q, want %q", mgr.dataDir, fallbackRoot)
	}
	if got, want := mgr.client.SecretPath(), filepath.Join(fallbackRoot, "data", "redis", "redis.pass"); got != want {
		t.Fatalf("fallback secret = %q, want %q", got, want)
	}
}

func TestRedisCLIEnvironmentIsMinimal(t *testing.T) {
	t.Setenv("SAOPANEL_TOKEN", "node-secret")
	t.Setenv("HTTPS_PROXY", "http://user:pass@proxy")
	t.Setenv("HOME", "/home/test")
	t.Setenv("LANG", "zh_CN.UTF-8")
	env := redisctl.CLIEnv([]string{
		"REDISCLI_AUTH=redis-secret",
		"LC_ALL=C",
		"AWS_SECRET_ACCESS_KEY=cloud-secret",
	})
	joined := strings.Join(env, "\n")
	for _, forbidden := range []string{"SAOPANEL_TOKEN", "node-secret", "HTTPS_PROXY", "cloud-secret"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("environment leaked %q: %v", forbidden, env)
		}
	}
	for _, required := range []string{"REDISCLI_AUTH=redis-secret", "HOME=/home/test", "LANG=zh_CN.UTF-8", "LC_ALL=C"} {
		if !strings.Contains(joined, required) {
			t.Fatalf("environment missing %q: %v", required, env)
		}
	}
}
