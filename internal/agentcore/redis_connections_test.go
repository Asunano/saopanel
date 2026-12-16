package agentcore

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"saopanel/internal/redisctl"
	"saopanel/pkg/protocol"
)

type agentRedisFakeCall struct {
	args []string
	env  []string
}

type agentRedisFakeExec struct {
	calls []agentRedisFakeCall
	fn    func(args []string, env []string) ([]byte, []byte, error)
}

func (f *agentRedisFakeExec) Run(_ context.Context, _ string, args []string, env []string) ([]byte, []byte, error) {
	f.calls = append(f.calls, agentRedisFakeCall{
		args: append([]string(nil), args...), env: append([]string(nil), env...),
	})
	if f.fn != nil {
		return f.fn(args, env)
	}
	return []byte("PONG\n"), nil, nil
}

func agentRedisCommand(args []string) string {
	for i, arg := range args {
		if (arg == "--raw" || arg == "--json") && i+1 < len(args) {
			return strings.Join(args[i+1:], " ")
		}
	}
	return strings.Join(args, " ")
}

type redisConnTestEnv struct {
	mgr    *agentRedis
	root   string
	cli    string
	secret string
}

func newRedisConnTestEnv(t *testing.T, exec redisctl.Executor) *redisConnTestEnv {
	t.Helper()
	dir := t.TempDir()
	cli := filepath.Join(dir, "redis-cli")
	if err := os.WriteFile(cli, []byte("fake"), 0o700); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(dir, "redis.pass")
	if err := os.WriteFile(secret, []byte("localpw\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := &redisConnTestEnv{
		root: filepath.Join(dir, "root"), cli: cli, secret: secret,
	}
	env.mgr = env.newAgent(exec)
	return env
}

func (e *redisConnTestEnv) newAgent(exec redisctl.Executor) *agentRedis {
	client := redisctl.NewClient(redisctl.Options{
		CLI: e.cli, Socket: filepath.Join(filepath.Dir(e.cli), "redis.sock"),
		SecretPath: e.secret, Executor: exec,
	})
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	return &agentRedis{
		client: client, dataDir: e.root, now: func() time.Time { return now },
		lock: &sync.Mutex{}, publish: func(string, string) error { return nil },
	}
}

func sliceContains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func connectionInput(id string) protocol.RedisConnectionInput {
	return protocol.RedisConnectionInput{
		ID: id, Name: "Prod " + id, Host: "10.0.0.9", Port: 6380, Password: "secretpw",
	}
}

func TestAgentRedisConnectionCreateAndStore(t *testing.T) {
	exec := &agentRedisFakeExec{fn: func(args []string, _ []string) ([]byte, []byte, error) {
		if agentRedisCommand(args) == "PING" {
			return []byte("PONG\n"), nil, nil
		}
		return nil, nil, nil
	}}
	env := newRedisConnTestEnv(t, exec)
	ctx := context.Background()
	list, err := env.mgr.ListConnections(ctx)
	if err != nil || list.Connections == nil || len(list.Connections) != 0 {
		t.Fatalf("empty list = %+v err=%v", list, err)
	}
	view, err := env.mgr.CreateConnection(ctx, connectionInput("prod-1"))
	if err != nil {
		t.Fatal(err)
	}
	if view.ID != "prod-1" || view.Name != "Prod prod-1" || view.Host != "10.0.0.9" ||
		view.Port != 6380 || !view.HasPassword || view.CreatedAt != "2026-12-15T10:00:00Z" {
		t.Fatalf("view = %+v", view)
	}
	if len(exec.calls) != 1 {
		t.Fatalf("ping calls = %+v", exec.calls)
	}
	call := exec.calls[0]
	if !strings.HasPrefix(strings.Join(call.args, " "), "-h 10.0.0.9 -p 6380 -e --no-auth-warning --raw PING") {
		t.Fatalf("ping args = %v", call.args)
	}
	if !sliceContains(call.env, "REDISCLI_AUTH=secretpw") {
		t.Fatalf("ping env = %v", call.env)
	}
	storePath := filepath.Join(env.root, "state", "redis-connections.json")
	info, err := os.Lstat(storePath)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Fatalf("store info = %v err=%v", info, err)
	}
	stateInfo, err := os.Lstat(filepath.Dir(storePath))
	if err != nil || !stateInfo.IsDir() || stateInfo.Mode().Perm() != 0o700 {
		t.Fatalf("state dir = %v err=%v", stateInfo, err)
	}
	raw, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"password": "secretpw"`, `"created_at": "2026-12-15T10:00:00Z"`, `"id": "prod-1"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("store missing %q: %s", want, raw)
		}
	}
	list, err = env.newAgent(&agentRedisFakeExec{}).ListConnections(ctx)
	if err != nil || len(list.Connections) != 1 || list.Connections[0].ID != "prod-1" ||
		!list.Connections[0].HasPassword {
		t.Fatalf("reloaded list = %+v err=%v", list, err)
	}
}

func TestAgentRedisConnectionDuplicateAndDelete(t *testing.T) {
	exec := &agentRedisFakeExec{fn: func([]string, []string) ([]byte, []byte, error) {
		return []byte("PONG\n"), nil, nil
	}}
	env := newRedisConnTestEnv(t, exec)
	ctx := context.Background()
	if _, err := env.mgr.CreateConnection(ctx, connectionInput("prod-1")); err != nil {
		t.Fatal(err)
	}
	before := len(exec.calls)
	if _, err := env.mgr.CreateConnection(ctx, connectionInput("prod-1")); redisctl.CodeOf(err) != protocol.CodeRedisConnectionExists {
		t.Fatalf("duplicate code = %s err=%v", redisctl.CodeOf(err), err)
	}
	if len(exec.calls) != before {
		t.Fatal("duplicate create ran PING")
	}
	if err := env.mgr.DeleteConnection(ctx, "missing"); redisctl.CodeOf(err) != protocol.CodeRedisConnectionNotFound {
		t.Fatalf("missing delete code = %s err=%v", redisctl.CodeOf(err), err)
	}
	if err := env.mgr.DeleteConnection(ctx, "BAD"); redisctl.CodeOf(err) != protocol.CodeRedisRequestInvalid {
		t.Fatalf("bad id delete code = %s", redisctl.CodeOf(err))
	}
	if err := env.mgr.DeleteConnection(ctx, "prod-1"); err != nil {
		t.Fatal(err)
	}
	list, err := env.mgr.ListConnections(ctx)
	if err != nil || len(list.Connections) != 0 {
		t.Fatalf("after delete = %+v err=%v", list, err)
	}
}

func TestAgentRedisConnectionCreateNoPassword(t *testing.T) {
	exec := &agentRedisFakeExec{fn: func([]string, []string) ([]byte, []byte, error) {
		return []byte("PONG\n"), nil, nil
	}}
	env := newRedisConnTestEnv(t, exec)
	in := connectionInput("nopw")
	in.Password = ""
	view, err := env.mgr.CreateConnection(context.Background(), in)
	if err != nil || view.HasPassword {
		t.Fatalf("view = %+v err=%v", view, err)
	}
	if len(exec.calls) != 1 || len(exec.calls[0].env) != 1 || exec.calls[0].env[0] != "LC_ALL=C" {
		t.Fatalf("env = %+v", exec.calls)
	}
	raw, err := os.ReadFile(filepath.Join(env.root, "state", "redis-connections.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"password"`) {
		t.Fatalf("empty password stored: %s", raw)
	}
}

func TestAgentRedisConnectionValidationFailures(t *testing.T) {
	exec := &agentRedisFakeExec{}
	env := newRedisConnTestEnv(t, exec)
	ctx := context.Background()
	cases := []protocol.RedisConnectionInput{
		{ID: "local", Name: "n", Host: "127.0.0.1", Port: 6379},
		{ID: "ok", Name: "", Host: "127.0.0.1", Port: 6379},
		{ID: "ok", Name: "n", Host: "http://x", Port: 6379},
		{ID: "ok", Name: "n", Host: "127.0.0.1", Port: 0},
		{ID: "ok", Name: "n", Host: "127.0.0.1", Port: 6379, Password: "a\nb"},
	}
	for i, in := range cases {
		if _, err := env.mgr.CreateConnection(ctx, in); redisctl.CodeOf(err) != protocol.CodeRedisRequestInvalid {
			t.Fatalf("case %d code = %s err=%v", i, redisctl.CodeOf(err), err)
		}
	}
	if len(exec.calls) != 0 {
		t.Fatalf("invalid inputs reached redis-cli: %+v", exec.calls)
	}
	if _, err := os.Lstat(filepath.Join(env.root, "state", "redis-connections.json")); !os.IsNotExist(err) {
		t.Fatalf("invalid create wrote store: %v", err)
	}
}

func TestAgentRedisConnectionRejectsMetadataAndPingFailure(t *testing.T) {
	ctx := context.Background()
	exec := &agentRedisFakeExec{fn: func([]string, []string) ([]byte, []byte, error) {
		return nil, []byte("connection refused"), errFakeBackup
	}}
	env := newRedisConnTestEnv(t, exec)
	cases := []struct {
		name, host, wantMsg string
	}{
		{"metadata ip", "169.254.169.254", "元数据"},
		{"metadata hostname", "metadata.google.internal", "元数据"},
		{"ping failure", "127.0.0.1", "无法连接远程 Redis"},
	}
	for _, tc := range cases {
		in := connectionInput("blocked")
		in.Host = tc.host
		in.Password = "topsecret123"
		_, err := env.mgr.CreateConnection(ctx, in)
		if redisctl.CodeOf(err) != protocol.CodeRedisConnectionFailed {
			t.Fatalf("%s code = %s err=%v", tc.name, redisctl.CodeOf(err), err)
		}
		if !strings.Contains(err.Error(), tc.wantMsg) || strings.Contains(err.Error(), "topsecret123") {
			t.Fatalf("%s message = %q", tc.name, err.Error())
		}
	}
	if len(exec.calls) != 1 {
		t.Fatalf("metadata reached ping or ping retried: %+v", exec.calls)
	}
	list, err := env.mgr.ListConnections(ctx)
	if err != nil || len(list.Connections) != 0 {
		t.Fatalf("failed creates were saved: %+v err=%v", list, err)
	}

	// Injected resolver outcomes: blocked IP and resolution failure.
	env = newRedisConnTestEnv(t, &agentRedisFakeExec{})
	env.mgr.resolveHost = func(context.Context, string) error { return errNetTargetBlocked }
	if _, err := env.mgr.CreateConnection(ctx, connectionInput("dns-blocked")); redisctl.CodeOf(err) != protocol.CodeRedisConnectionFailed {
		t.Fatalf("injected blocked code = %s err=%v", redisctl.CodeOf(err), err)
	}
	env.mgr.resolveHost = func(context.Context, string) error { return errNetNoAddress }
	if _, err := env.mgr.CreateConnection(ctx, connectionInput("dns-fail")); redisctl.CodeOf(err) != protocol.CodeRedisConnectionFailed {
		t.Fatalf("injected resolve fail code = %s err=%v", redisctl.CodeOf(err), err)
	}
}

func TestAgentRedisConnectionPingRequiresPongAndTimesOut(t *testing.T) {
	ctx := context.Background()
	exec := &agentRedisFakeExec{fn: func([]string, []string) ([]byte, []byte, error) {
		return []byte("NOPE\n"), nil, nil
	}}
	env := newRedisConnTestEnv(t, exec)
	_, err := env.mgr.CreateConnection(ctx, connectionInput("nopong"))
	if redisctl.CodeOf(err) != protocol.CodeRedisConnectionFailed ||
		!strings.Contains(err.Error(), "无法连接远程 Redis") {
		t.Fatalf("no-pong code = %s err=%v", redisctl.CodeOf(err), err)
	}
	if len(exec.calls) != 1 {
		t.Fatalf("calls = %+v", exec.calls)
	}
}
