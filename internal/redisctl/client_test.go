package redisctl

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

type execCall struct {
	name string
	args []string
	env  []string
}

type fakeExecutor struct {
	calls []execCall
	fn    func(args []string) ([]byte, []byte, error)
}

func (f *fakeExecutor) Run(_ context.Context, name string, args []string, env []string) ([]byte, []byte, error) {
	f.calls = append(f.calls, execCall{name: name, args: append([]string(nil), args...), env: append([]string(nil), env...)})
	if f.fn == nil {
		return nil, nil, errors.New("unexpected command")
	}
	return f.fn(args)
}

func testClient(t *testing.T, fn func([]string) ([]byte, []byte, error)) (*Client, *fakeExecutor, string) {
	t.Helper()
	dir := t.TempDir()
	cli := filepath.Join(dir, "redis-cli")
	if err := os.WriteFile(cli, []byte("fake"), 0o700); err != nil {
		t.Fatal(err)
	}
	secretPath := filepath.Join(dir, "redis.pass")
	if err := os.WriteFile(secretPath, []byte("s3cr3t\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	exec := &fakeExecutor{fn: fn}
	client := NewClient(Options{
		CLI: cli, Socket: filepath.Join(dir, "redis.sock"),
		SecretPath: secretPath, Executor: exec,
	})
	return client, exec, secretPath
}

func commandOf(args []string) string {
	for i, arg := range args {
		if (arg == "--raw" || arg == "--json") && i+1 < len(args) {
			return strings.Join(args[i+1:], " ")
		}
	}
	return strings.Join(args, " ")
}

func TestStatusParsesInfoConfigAndCounters(t *testing.T) {
	client, exec, _ := testClient(t, func(args []string) ([]byte, []byte, error) {
		switch {
		case commandOf(args) == "INFO":
			return []byte("# Server\r\nredis_version:7.2.4\r\nuptime_in_seconds:99\r\n" +
				"connected_clients:3\r\nused_memory:2048\r\nused_memory_human:2.00K\r\n" +
				"maxmemory:4096\r\nmaxmemory_policy:allkeys-lru\r\nkeyspace_hits:10\r\n" +
				"keyspace_misses:2\r\nrdb_last_save_time:1700000000\r\naof_enabled:1\r\n"), nil, nil
		case commandOf(args) == "DBSIZE":
			return []byte("12\n"), nil, nil
		case commandOf(args) == "CONFIG GET maxmemory":
			return []byte("maxmemory\n4096\n"), nil, nil
		case commandOf(args) == "CONFIG GET maxmemory-policy":
			return []byte("maxmemory-policy\nallkeys-lru\n"), nil, nil
		case commandOf(args) == "CONFIG GET appendonly":
			return []byte("appendonly\nyes\n"), nil, nil
		case commandOf(args) == "CONFIG GET save":
			return []byte("save\n3600 1 300 100\n"), nil, nil
		case commandOf(args) == "SLOWLOG LEN":
			return []byte("2\n"), nil, nil
		default:
			return nil, nil, errors.New("unexpected " + commandOf(args))
		}
	})
	status, err := client.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if status.Version != "7.2.4" || status.UptimeSeconds != 99 || status.DBSize != 12 ||
		status.SlowlogLen != 2 || !status.AOFEnabled || status.Config.Save != "3600 1 300 100" {
		t.Fatalf("status = %+v", status)
	}
	if status.Config.MaxMemoryPolicy != "allkeys-lru" || status.KeyspaceHits != 10 {
		t.Fatalf("config = %+v", status.Config)
	}
	if status.Config.MaxMemory != "4096" || status.Config.AppendOnly != "yes" {
		t.Fatalf("config values mixed with names: %+v", status.Config)
	}
	if len(exec.calls) == 0 {
		t.Fatal("redis-cli was not invoked")
	}
	for _, call := range exec.calls {
		if strings.Contains(strings.Join(call.args, " "), "s3cr3t") {
			t.Fatal("password appeared in argv")
		}
		if !contains(call.env, "REDISCLI_AUTH=s3cr3t") {
			t.Fatalf("env = %v", call.env)
		}
	}
}

func TestScanParsesCursorAndUTF8Keys(t *testing.T) {
	client, exec, _ := testClient(t, func(args []string) ([]byte, []byte, error) {
		if commandOf(args) != "SCAN 7 MATCH user:* COUNT 100" {
			return nil, nil, errors.New("unexpected " + commandOf(args))
		}
		return []byte(`["42",["foo bar","中文 key","bad\nkey","bad\tkey"]]`), nil, nil
	})
	res, err := client.Scan(context.Background(), "user:*", "7")
	if err != nil {
		t.Fatal(err)
	}
	if res.Cursor != "42" || res.Count != 2 || res.Skipped != 2 ||
		res.Keys[0] != "foo bar" || res.Keys[1] != "中文 key" {
		t.Fatalf("scan = %+v", res)
	}
	args := strings.Join(exec.calls[0].args, " ")
	if !strings.Contains(args, "--no-auth-warning") || !strings.Contains(args, "--json") ||
		!strings.Contains(args, " -e ") {
		t.Fatalf("redis-cli flags = %v", exec.calls[0].args)
	}
}

func TestScanDoesNotFabricateBinaryKeys(t *testing.T) {
	client, _, _ := testClient(t, func([]string) ([]byte, []byte, error) {
		raw := []byte(`["0",["ok","`)
		raw = append(raw, 0xff)
		raw = append(raw, []byte(`"]]`)...)
		return raw, nil, nil
	})
	if _, err := client.Scan(context.Background(), "*", "0"); CodeOf(err) != protocol.CodeRedisUnsupported {
		t.Fatalf("binary SCAN code = %s err = %v", CodeOf(err), err)
	}
}

func TestConfigValueKeepsEmptyAndMultiPartValues(t *testing.T) {
	if got, err := configValue([]byte("save\n\n"), "save"); err != nil || got != "" {
		t.Fatalf("empty save = %q err = %v", got, err)
	}
	if got, err := configValue([]byte("save\n3600 1 300 100\n"), "save"); err != nil ||
		got != "3600 1 300 100" {
		t.Fatalf("multi save = %q err = %v", got, err)
	}
	if _, err := configValue([]byte("maxmemory\n"), "maxmemory"); CodeOf(err) != protocol.CodeRedisError {
		t.Fatalf("missing value code = %s", CodeOf(err))
	}
}

func TestClientClassifiesErrorsWithoutLeakingSecret(t *testing.T) {
	client, _, _ := testClient(t, func([]string) ([]byte, []byte, error) {
		return nil, []byte("NOAUTH s3cr3t authentication required"), errors.New("exit 1")
	})
	_, err := client.Run(context.Background(), "PING")
	if CodeOf(err) != protocol.CodeRedisAuthFailed {
		t.Fatalf("code = %s err = %v", CodeOf(err), err)
	}
	if strings.Contains(err.Error(), "s3cr3t") {
		t.Fatalf("secret leaked in error: %v", err)
	}
}

func TestClientClassifiesConnectionAndCLIErrors(t *testing.T) {
	cases := []struct {
		stderr string
		code   string
	}{
		{"Could not connect to Redis at /run/x: No such file or directory", protocol.CodeRedisUnavailable},
		{"Unrecognized option or bad number of args for: '--json'", protocol.CodeRedisUnsupported},
		{"permission denied", protocol.CodeRedisCLIMissing},
	}
	for _, tc := range cases {
		client, _, _ := testClient(t, func([]string) ([]byte, []byte, error) {
			return nil, []byte(tc.stderr), errors.New("exit 1")
		})
		if _, err := client.Run(context.Background(), "PING"); CodeOf(err) != tc.code {
			t.Fatalf("%q code = %s err = %v", tc.stderr, CodeOf(err), err)
		}
	}
}

func TestClientReportsMissingCLIAndSecret(t *testing.T) {
	dir := t.TempDir()
	exec := &fakeExecutor{}
	client := NewClient(Options{
		CLI: filepath.Join(dir, "missing"), SecretPath: filepath.Join(dir, "missing.pass"),
		Socket: filepath.Join(dir, "redis.sock"), Executor: exec,
	})
	if _, err := client.Run(context.Background(), "PING"); CodeOf(err) != protocol.CodeRedisCLIMissing {
		t.Fatalf("missing cli code = %s err = %v", CodeOf(err), err)
	}
	cli := filepath.Join(dir, "redis-cli")
	if err := os.WriteFile(cli, []byte("fake"), 0o700); err != nil {
		t.Fatal(err)
	}
	client = NewClient(Options{
		CLI: cli, SecretPath: filepath.Join(dir, "missing.pass"),
		Socket: filepath.Join(dir, "redis.sock"), Executor: exec,
	})
	if _, err := client.Run(context.Background(), "PING"); CodeOf(err) != protocol.CodeRedisUnavailable {
		t.Fatalf("missing secret code = %s err = %v", CodeOf(err), err)
	}
}

func TestWideSecretPermissionsAreRejected(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not expose POSIX permission bits for this assertion")
	}
	dir := t.TempDir()
	cli := filepath.Join(dir, "redis-cli")
	if err := os.WriteFile(cli, []byte("fake"), 0o700); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(dir, "wide.pass")
	if err := os.WriteFile(secret, []byte("s3cr3t\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(secret, 0o644); err != nil {
		t.Fatal(err)
	}
	exec := &fakeExecutor{}
	client := NewClient(Options{
		CLI: cli, SecretPath: secret,
		Socket: filepath.Join(dir, "redis.sock"), Executor: exec,
	})
	if _, err := client.Run(context.Background(), "PING"); CodeOf(err) != protocol.CodeRedisUnavailable {
		t.Fatalf("wide mode code = %s err = %v", CodeOf(err), err)
	}
}

func TestCLIAndSecretSymlinksAreRejected(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "redis-cli-real")
	if err := os.WriteFile(target, []byte("fake"), 0o700); err != nil {
		t.Fatal(err)
	}
	cliLink := filepath.Join(dir, "redis-cli")
	secretTarget := filepath.Join(dir, "redis.pass-real")
	if err := os.WriteFile(secretTarget, []byte("s3cr3t\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	secretLink := filepath.Join(dir, "redis.pass")
	if err := os.Symlink(target, cliLink); err != nil {
		t.Logf("symlink unavailable: %v", err)
		return
	}
	if err := os.Symlink(secretTarget, secretLink); err != nil {
		t.Fatal(err)
	}
	client := NewClient(Options{
		CLI: cliLink, Socket: filepath.Join(dir, "redis.sock"),
		SecretPath: secretLink, Executor: &fakeExecutor{},
	})
	if _, err := client.Run(context.Background(), "PING"); CodeOf(err) != protocol.CodeRedisCLIMissing {
		t.Fatalf("cli symlink code = %s err = %v", CodeOf(err), err)
	}
	client = NewClient(Options{
		CLI: target, Socket: filepath.Join(dir, "redis.sock"),
		SecretPath: secretLink, Executor: &fakeExecutor{},
	})
	if _, err := client.Run(context.Background(), "PING"); CodeOf(err) != protocol.CodeRedisUnavailable {
		t.Fatalf("secret symlink code = %s err = %v", CodeOf(err), err)
	}
}

func TestDeleteRequiresExactConfirmAndUsesOnlyDEL(t *testing.T) {
	client, exec, _ := testClient(t, func(args []string) ([]byte, []byte, error) {
		if commandOf(args) != "DEL a key" {
			return nil, nil, errors.New("unexpected " + commandOf(args))
		}
		return []byte("1\n"), nil, nil
	})
	if _, err := client.Delete(context.Background(), "a key", "A key"); CodeOf(err) != protocol.CodeRedisConfirmInvalid {
		t.Fatalf("confirm code = %s err = %v", CodeOf(err), err)
	}
	res, err := client.Delete(context.Background(), "a key", "a key")
	if err != nil || !res.Deleted {
		t.Fatalf("delete = %+v err = %v", res, err)
	}
	if len(exec.calls) != 1 {
		t.Fatalf("calls = %+v", exec.calls)
	}
}

func TestBackupCommandUsesEnvironmentAuth(t *testing.T) {
	client, exec, _ := testClient(t, func(args []string) ([]byte, []byte, error) {
		return []byte(""), nil, nil
	})
	path := filepath.Join(t.TempDir(), "redis-20261129-120000.rdb")
	if err := client.BackupTo(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	if len(exec.calls) != 1 {
		t.Fatalf("calls = %+v", exec.calls)
	}
	call := exec.calls[0]
	joined := strings.Join(call.args, " ")
	if !strings.Contains(joined, "--rdb "+path) ||
		!strings.Contains(joined, " -e ") ||
		strings.Contains(joined, "s3cr3t") {
		t.Fatalf("backup argv = %v", call.args)
	}
	if !contains(call.env, "REDISCLI_AUTH=s3cr3t") {
		t.Fatalf("backup env = %v", call.env)
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
