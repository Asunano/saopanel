package redisctl

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func newRemoteTestClient(t *testing.T, host string, port int, password string,
	fn func([]string) ([]byte, []byte, error)) (*Client, *fakeExecutor) {
	t.Helper()
	dir := t.TempDir()
	cli := filepath.Join(dir, "redis-cli")
	if err := os.WriteFile(cli, []byte("fake"), 0o700); err != nil {
		t.Fatal(err)
	}
	exec := &fakeExecutor{fn: fn}
	client := NewRemoteClient(Options{
		CLI: cli, Host: host, Port: port, Password: password, Executor: exec,
	})
	return client, exec
}

func TestRemoteClientRunUsesTargetAndAuth(t *testing.T) {
	client, exec := newRemoteTestClient(t, "10.0.0.9", 6380, "s3cr3t",
		func([]string) ([]byte, []byte, error) { return []byte("PONG\n"), nil, nil })
	if out, err := client.Run(context.Background(), "PING"); err != nil || string(out) != "PONG\n" {
		t.Fatalf("ping = %q err=%v", out, err)
	}
	if len(exec.calls) != 1 {
		t.Fatalf("calls = %+v", exec.calls)
	}
	call := exec.calls[0]
	wantArgs := []string{"-h", "10.0.0.9", "-p", "6380", "-e", "--no-auth-warning", "--raw", "PING"}
	if !reflect.DeepEqual(call.args, wantArgs) {
		t.Fatalf("args = %v, want %v", call.args, wantArgs)
	}
	if !reflect.DeepEqual(call.env, []string{"REDISCLI_AUTH=s3cr3t", "LC_ALL=C"}) {
		t.Fatalf("env = %v", call.env)
	}
	if client.SocketPath() != "" || client.SecretPath() != "" {
		t.Fatalf("remote client kept local paths: socket=%q secret=%q",
			client.SocketPath(), client.SecretPath())
	}
}

func TestRemoteClientNoPasswordOmitsAuthEnv(t *testing.T) {
	client, exec := newRemoteTestClient(t, "127.0.0.1", 6379, "",
		func([]string) ([]byte, []byte, error) { return []byte("PONG\n"), nil, nil })
	if _, err := client.Run(context.Background(), "PING"); err != nil {
		t.Fatal(err)
	}
	call := exec.calls[0]
	if !reflect.DeepEqual(call.env, []string{"LC_ALL=C"}) {
		t.Fatalf("no-password env = %v, want only LC_ALL=C", call.env)
	}
	for _, item := range call.env {
		if strings.HasPrefix(item, "REDISCLI_AUTH=") {
			t.Fatalf("no-password env set auth: %v", call.env)
		}
	}
	if strings.Contains(strings.Join(call.args, " "), "redis.pass") {
		t.Fatalf("remote args mention local secret: %v", call.args)
	}
}

func TestRemoteClientHostOptionSelectsRemote(t *testing.T) {
	dir := t.TempDir()
	cli := filepath.Join(dir, "redis-cli")
	if err := os.WriteFile(cli, []byte("fake"), 0o700); err != nil {
		t.Fatal(err)
	}
	exec := &fakeExecutor{fn: func([]string) ([]byte, []byte, error) {
		return []byte("PONG\n"), nil, nil
	}}
	client := NewClient(Options{
		CLI: cli, Host: "redis.example", Port: 6381, Password: "pw", Executor: exec,
	})
	if _, err := client.Run(context.Background(), "PING"); err != nil {
		t.Fatal(err)
	}
	call := exec.calls[0]
	for _, want := range []string{"-h", "redis.example", "-p", "6381"} {
		if !contains(call.args, want) {
			t.Fatalf("args = %v, missing %q", call.args, want)
		}
	}
	if contains(call.args, "-s") {
		t.Fatalf("remote args contain -s: %v", call.args)
	}
}

func assertRemoteCall(t *testing.T, call execCall, host string, port, db int, password string) {
	t.Helper()
	prefix := []string{"-h", host, "-p", strconv.Itoa(port)}
	if len(call.args) < len(prefix) || !reflect.DeepEqual(call.args[:len(prefix)], prefix) {
		t.Fatalf("args = %v, want prefix %v", call.args, prefix)
	}
	if contains(call.args, "-s") {
		t.Fatalf("remote call kept -s: %v", call.args)
	}
	wantDB := []string{}
	if db > 0 {
		wantDB = []string{"-n", strconv.Itoa(db)}
	}
	rest := call.args[len(prefix):]
	if len(wantDB) > 0 {
		if len(rest) < 2 || !reflect.DeepEqual(rest[:2], wantDB) {
			t.Fatalf("args = %v, want -n %d before -e", call.args, db)
		}
		rest = rest[2:]
	} else if contains(call.args, "-n") {
		t.Fatalf("db 0 call carried -n: %v", call.args)
	}
	if len(rest) < 3 || rest[0] != "-e" || rest[1] != "--no-auth-warning" {
		t.Fatalf("args = %v, want -e --no-auth-warning", call.args)
	}
	if password == "" {
		for _, item := range call.env {
			if strings.HasPrefix(item, "REDISCLI_AUTH=") {
				t.Fatalf("no-password call set auth env: %v", call.env)
			}
		}
		return
	}
	wantEnv := []string{"REDISCLI_AUTH=" + password, "LC_ALL=C"}
	if !reflect.DeepEqual(call.env, wantEnv) {
		t.Fatalf("env = %v, want %v", call.env, wantEnv)
	}
}

func remoteCommandReplies(args []string) ([]byte, []byte, error) {
	cmd := commandOf(args)
	switch {
	case strings.HasPrefix(cmd, "SCAN "):
		return []byte(`["0",[]]`), nil, nil
	case strings.HasPrefix(cmd, "TYPE "):
		return []byte("string\n"), nil, nil
	case strings.HasPrefix(cmd, "TTL "):
		return []byte("-1\n"), nil, nil
	case strings.HasPrefix(cmd, "MEMORY "):
		return []byte("10\n"), nil, nil
	case strings.HasPrefix(cmd, "STRLEN "):
		return []byte("1\n"), nil, nil
	case strings.HasPrefix(cmd, "GETRANGE "):
		return []byte("v\n"), nil, nil
	case strings.HasPrefix(cmd, "EXISTS a"):
		return []byte("1\n"), nil, nil
	case strings.HasPrefix(cmd, "EXISTS "):
		return []byte("0\n"), nil, nil
	case strings.HasPrefix(cmd, "DEL "):
		return []byte("1\n"), nil, nil
	default:
		return []byte("OK\n"), nil, nil
	}
}

func TestRemoteClientDBCommandsKeepTargetAndDB(t *testing.T) {
	const host = "192.0.2.10"
	const port = 6382
	const password = "pw"
	client, exec := newRemoteTestClient(t, host, port, password, remoteCommandReplies)
	ctx := context.Background()
	from := 0
	checkFrom := func(db int) {
		t.Helper()
		if len(exec.calls) == from {
			t.Fatalf("db %d ran no command", db)
		}
		for _, call := range exec.calls[from:] {
			assertRemoteCall(t, call, host, port, db, password)
		}
		from = len(exec.calls)
	}

	if _, err := client.ScanDB(ctx, 2, "user:*", "0"); err != nil {
		t.Fatalf("scan: %v", err)
	}
	checkFrom(2)
	if _, err := client.ValueDB(ctx, 3, "k"); err != nil {
		t.Fatalf("value: %v", err)
	}
	checkFrom(3)
	value := "v"
	if _, err := client.Create(ctx, 4, protocol.RedisKeyWriteRequest{
		Key: "k", Type: "string", TTLSeconds: 0, Value: &value,
	}); err != nil {
		t.Fatalf("create: %v", err)
	}
	checkFrom(4)
	if _, err := client.Update(ctx, 5, protocol.RedisKeyWriteRequest{
		Key: "k", Type: "string", TTLSeconds: 0, Value: &value,
	}); err != nil {
		t.Fatalf("update: %v", err)
	}
	checkFrom(5)
	if _, err := client.DeleteKeys(ctx, 6, protocol.RedisDeleteKeysRequest{
		Keys: []string{"a", "b"}, Confirm: RedisConfirmDelete,
	}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	checkFrom(6)
	if _, err := client.Expire(ctx, 7, protocol.RedisExpireRequest{
		Keys: []string{"a"}, TTLSeconds: 0,
	}); err != nil {
		t.Fatalf("expire: %v", err)
	}
	checkFrom(7)
	if _, err := client.Flush(ctx, 8, RedisConfirmFlush); err != nil {
		t.Fatalf("flush: %v", err)
	}
	checkFrom(8)
}

func TestRemoteBackupToUsesTargetAndAuth(t *testing.T) {
	const host = "10.1.2.3"
	const password = "backuppw"
	client, exec := newRemoteTestClient(t, host, 6379, password,
		func([]string) ([]byte, []byte, error) { return nil, nil, nil })
	path := "/tmp/redis-remote.rdb"
	if err := client.BackupTo(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	if len(exec.calls) != 1 {
		t.Fatalf("calls = %+v", exec.calls)
	}
	call := exec.calls[0]
	wantArgs := []string{"-h", host, "-p", "6379", "-e", "--no-auth-warning", "--rdb", path}
	if !reflect.DeepEqual(call.args, wantArgs) {
		t.Fatalf("args = %v, want %v", call.args, wantArgs)
	}
	if !reflect.DeepEqual(call.env, []string{"REDISCLI_AUTH=" + password, "LC_ALL=C"}) {
		t.Fatalf("env = %v", call.env)
	}
}

func TestRemoteClientErrorRedactsPassword(t *testing.T) {
	const password = "supersecretpassword"
	client, _ := newRemoteTestClient(t, "10.0.0.9", 6379, password,
		func([]string) ([]byte, []byte, error) {
			return nil, []byte("WRONGPASS " + password + " authentication required"),
				errors.New("exit 1")
		})
	_, err := client.Run(context.Background(), "PING")
	if CodeOf(err) != protocol.CodeRedisAuthFailed {
		t.Fatalf("code = %s err=%v", CodeOf(err), err)
	}
	if strings.Contains(err.Error(), password) {
		t.Fatalf("password leaked in error: %v", err)
	}
}

func TestNormalizeConnectionInputValidAndTrimmed(t *testing.T) {
	valid := []protocol.RedisConnectionInput{
		{ID: "prod-1", Name: "prod", Host: "redis.example.com", Port: 6379},
		{ID: "a", Name: "x", Host: "127.0.0.1", Port: 1},
		{ID: "a_b", Name: "x", Host: "::1", Port: 65535, Password: "p w"},
		{ID: "c0", Name: "中文名", Host: "Redis-1.Example.COM", Port: 6380},
	}
	for _, in := range valid {
		req := in
		if err := NormalizeConnectionInput(&req); err != nil {
			t.Fatalf("valid %+v: %v", in, err)
		}
	}
	in := protocol.RedisConnectionInput{
		ID: "prod-1", Name: "  prod  ", Host: "  redis.example.com  ", Port: 6379,
		Password: " secret ",
	}
	if err := NormalizeConnectionInput(&in); err != nil {
		t.Fatal(err)
	}
	if in.Name != "prod" || in.Host != "redis.example.com" || in.Password != " secret " {
		t.Fatalf("normalized = %+v", in)
	}
}

func TestNormalizeConnectionInputRejectsInvalid(t *testing.T) {
	long := strings.Repeat("a", 33)
	cases := []protocol.RedisConnectionInput{
		{ID: "", Name: "n", Host: "127.0.0.1", Port: 6379},
		{ID: "local", Name: "n", Host: "127.0.0.1", Port: 6379},
		{ID: "Upper", Name: "n", Host: "127.0.0.1", Port: 6379},
		{ID: "-bad", Name: "n", Host: "127.0.0.1", Port: 6379},
		{ID: long, Name: "n", Host: "127.0.0.1", Port: 6379},
		{ID: "bad id", Name: "n", Host: "127.0.0.1", Port: 6379},
		{ID: "ok", Name: "  ", Host: "127.0.0.1", Port: 6379},
		{ID: "ok", Name: strings.Repeat("名", 65), Host: "127.0.0.1", Port: 6379},
		{ID: "ok", Name: "bad\x00name", Host: "127.0.0.1", Port: 6379},
		{ID: "ok", Name: "n", Host: "", Port: 6379},
		{ID: "ok", Name: "n", Host: "a b", Port: 6379},
		{ID: "ok", Name: "n", Host: "http://x", Port: 6379},
		{ID: "ok", Name: "n", Host: "user@host", Port: 6379},
		{ID: "ok", Name: "n", Host: "host/path", Port: 6379},
		{ID: "ok", Name: "n", Host: `host\path`, Port: 6379},
		{ID: "ok", Name: "n", Host: "-bad.example", Port: 6379},
		{ID: "ok", Name: "n", Host: "bad-.example", Port: 6379},
		{ID: "ok", Name: "n", Host: "a..b", Port: 6379},
		{ID: "ok", Name: "n", Host: "[::1]", Port: 6379},
		{ID: "ok", Name: "n", Host: strings.Repeat("a", 254), Port: 6379},
		{ID: "ok", Name: "n", Host: "127.0.0.1", Port: 0},
		{ID: "ok", Name: "n", Host: "127.0.0.1", Port: 70000},
		{ID: "ok", Name: "n", Host: "127.0.0.1", Port: 6379, Password: strings.Repeat("p", 513)},
		{ID: "ok", Name: "n", Host: "127.0.0.1", Port: 6379, Password: "a\x00b"},
		{ID: "ok", Name: "n", Host: "127.0.0.1", Port: 6379, Password: "a\nb"},
		{ID: "ok", Name: "n", Host: "127.0.0.1", Port: 6379, Password: "a\rb"},
	}
	for i, in := range cases {
		req := in
		if err := NormalizeConnectionInput(&req); CodeOf(err) != protocol.CodeRedisRequestInvalid {
			t.Fatalf("case %d %+v code = %s err=%v", i, in, CodeOf(err), err)
		}
	}
}
