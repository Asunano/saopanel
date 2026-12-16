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
	calls      int
	err        error
	scanDB     int
	scanMatch  string
	scanCursor string
	valueDB    int
	valueKey   string
}

func (f *fakeRedisManager) Status(_ context.Context, db int, conn string) (protocol.RedisStatus, error) {
	f.calls++
	f.scanDB = db
	return protocol.RedisStatus{Version: "7.2.4"}, f.err
}

func (f *fakeRedisManager) Scan(_ context.Context, db int, conn, match, cursor string) (protocol.RedisScanResult, error) {
	f.calls++
	f.scanDB, f.scanMatch, f.scanCursor = db, match, cursor
	return protocol.RedisScanResult{}, f.err
}

func (f *fakeRedisManager) Value(_ context.Context, db int, conn, key string) (protocol.RedisValue, error) {
	f.calls++
	f.valueDB, f.valueKey = db, key
	return protocol.RedisValue{}, f.err
}

func (f *fakeRedisManager) Create(context.Context, int, string, protocol.RedisKeyWriteRequest) (protocol.RedisKeyWriteResult, error) {
	f.calls++
	return protocol.RedisKeyWriteResult{}, f.err
}

func (f *fakeRedisManager) Update(context.Context, int, string, protocol.RedisKeyWriteRequest) (protocol.RedisKeyWriteResult, error) {
	f.calls++
	return protocol.RedisKeyWriteResult{}, f.err
}

func (f *fakeRedisManager) DeleteKeys(context.Context, int, string, protocol.RedisDeleteKeysRequest) (protocol.RedisDeleteResult, error) {
	f.calls++
	return protocol.RedisDeleteResult{}, f.err
}

func (f *fakeRedisManager) Expire(context.Context, int, string, protocol.RedisExpireRequest) (protocol.RedisExpireResult, error) {
	f.calls++
	return protocol.RedisExpireResult{}, f.err
}

func (f *fakeRedisManager) Flush(context.Context, int, string, string) (protocol.RedisFlushResult, error) {
	f.calls++
	return protocol.RedisFlushResult{}, f.err
}

func (f *fakeRedisManager) Backup(context.Context, string) (protocol.RedisBackup, error) {
	f.calls++
	return protocol.RedisBackup{}, f.err
}

func (f *fakeRedisManager) ListBackups(context.Context, string) (protocol.RedisBackupList, error) {
	f.calls++
	return protocol.RedisBackupList{}, f.err
}

func (f *fakeRedisManager) DeleteBackup(context.Context, string, string, string) (protocol.RedisBackupDeleteResult, error) {
	f.calls++
	return protocol.RedisBackupDeleteResult{}, f.err
}

func (f *fakeRedisManager) OpenBackup(context.Context, string, string) (*os.File, os.FileInfo, error) {
	f.calls++
	return nil, nil, f.err
}

func (f *fakeRedisManager) ListConnections(context.Context) (protocol.RedisConnectionList, error) {
	f.calls++
	return protocol.RedisConnectionList{}, f.err
}

func (f *fakeRedisManager) CreateConnection(context.Context,
	protocol.RedisConnectionInput) (protocol.RedisConnection, error) {
	f.calls++
	return protocol.RedisConnection{}, f.err
}

func (f *fakeRedisManager) DeleteConnection(context.Context, string) error {
	f.calls++
	return f.err
}

func TestRedisToolNameIsFixed(t *testing.T) {
	a := &Agent{}
	for _, name := range []string{"redis.flushdb", "redis.manage ", "sec.ssh.harden"} {
		if _, ok := a.execRedisTool(context.Background(), "1", &protocol.ToolCall{Tool: name}); ok {
			t.Fatalf("redis tool accepted %q", name)
		}
	}
}

// TestRedisToolRejectsRemovedWrites is the P9-2 tool contract: the three read
// actions remain and the delete/backup/list_backups actions are gone, so a
// stale panel gets redis_unsupported instead of reaching Redis.
func TestRedisToolRejectsRemovedWrites(t *testing.T) {
	mgr := &fakeRedisManager{}
	for _, action := range []string{"delete", "backup", "list_backups", "flushall"} {
		frame, ok := execRedisToolWith(context.Background(), "1", &protocol.ToolCall{
			Tool: protocol.RedisTool, Args: []byte(`{"action":"` + action + `"}`),
		}, mgr)
		if !ok || frame.ToolResult == nil || frame.ToolResult.Code != protocol.CodeRedisUnsupported {
			t.Fatalf("action %q = %+v ok=%v", action, frame, ok)
		}
	}
	if mgr.calls != 0 {
		t.Fatalf("removed action reached manager: %d", mgr.calls)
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

	mgr = &fakeRedisManager{err: &redisTestError{code: protocol.CodeRedisTimeout}}
	frame, _ = execRedisToolWith(context.Background(), "1", &protocol.ToolCall{
		Tool: protocol.RedisTool, Args: []byte(`{"action":"scan"}`),
	}, mgr)
	if frame.ToolResult == nil || frame.ToolResult.OK ||
		frame.ToolResult.Code != protocol.CodeRedisTimeout {
		t.Fatalf("timeout mapping = %+v", frame.ToolResult)
	}
}

func TestRedisToolPassesDBAndDefaultsToZero(t *testing.T) {
	mgr := &fakeRedisManager{}
	frame, ok := execRedisToolWith(context.Background(), "1", &protocol.ToolCall{
		Tool: protocol.RedisTool, Args: []byte(`{"action":"scan","match":"user:*","cursor":"7"}`),
	}, mgr)
	if !ok || frame.ToolResult == nil || !frame.ToolResult.OK {
		t.Fatalf("scan = %+v ok=%v", frame, ok)
	}
	if mgr.scanDB != 0 || mgr.scanMatch != "user:*" || mgr.scanCursor != "7" {
		t.Fatalf("default scan = db %d match %q cursor %q", mgr.scanDB, mgr.scanMatch, mgr.scanCursor)
	}

	mgr = &fakeRedisManager{}
	frame, ok = execRedisToolWith(context.Background(), "1", &protocol.ToolCall{
		Tool: protocol.RedisTool, Args: []byte(`{"action":"scan","db":2,"match":"user:*","cursor":"7"}`),
	}, mgr)
	if !ok || frame.ToolResult == nil || !frame.ToolResult.OK {
		t.Fatalf("scan db2 = %+v ok=%v", frame, ok)
	}
	if mgr.scanDB != 2 || mgr.scanMatch != "user:*" || mgr.scanCursor != "7" {
		t.Fatalf("scan db2 = db %d match %q cursor %q", mgr.scanDB, mgr.scanMatch, mgr.scanCursor)
	}

	mgr = &fakeRedisManager{}
	frame, ok = execRedisToolWith(context.Background(), "1", &protocol.ToolCall{
		Tool: protocol.RedisTool, Args: []byte(`{"action":"value","key":"foo bar","db":3}`),
	}, mgr)
	if !ok || frame.ToolResult == nil || !frame.ToolResult.OK {
		t.Fatalf("value db3 = %+v ok=%v", frame, ok)
	}
	if mgr.valueDB != 3 || mgr.valueKey != "foo bar" {
		t.Fatalf("value db3 = db %d key %q", mgr.valueDB, mgr.valueKey)
	}

	mgr = &fakeRedisManager{}
	frame, _ = execRedisToolWith(context.Background(), "1", &protocol.ToolCall{
		Tool: protocol.RedisTool, Args: []byte(`{"action":"scan","db":256}`),
	}, mgr)
	if frame.ToolResult == nil || frame.ToolResult.OK ||
		frame.ToolResult.Code != protocol.CodeRedisRequestInvalid {
		t.Fatalf("invalid db = %+v", frame.ToolResult)
	}
	if mgr.calls != 0 {
		t.Fatalf("invalid db reached manager: %d", mgr.calls)
	}
}

func TestAgentRedisSecretPath(t *testing.T) {
	mgr := newAgentRedis("/tmp/root", "")
	want := filepath.Join("/tmp/root", "data", "redis", "redis.pass")
	if got := mgr.client.SecretPath(); got != want {
		t.Fatalf("default secret = %q, want %q", got, want)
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
	wantSecret := "/opt/saopanel/data/redis/redis.pass"
	if got := mgr.client.SecretPath(); got != wantSecret {
		t.Fatalf("secret = %q, want %q", got, wantSecret)
	}

	fallbackRoot := filepath.Join(t.TempDir(), "fallback-root")
	mgr = (&Agent{opts: Options{DataDir: fallbackRoot}}).redisManager()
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
