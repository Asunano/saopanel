package agentcore

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"saopanel/internal/redisctl"
	"saopanel/pkg/protocol"
)

func remoteTargetReplies(args []string) ([]byte, []byte, error) {
	for i, arg := range args {
		if arg == "--rdb" && i+1 < len(args) {
			if err := os.WriteFile(args[i+1], []byte("REDIS0011payload"), 0o600); err != nil {
				return nil, nil, err
			}
			return nil, nil, nil
		}
	}
	cmd := agentRedisCommand(args)
	switch {
	case cmd == "INFO":
		return []byte("# Server\r\nredis_version:7.2.4\r\ntcp_port:6379\r\n" +
			"# Keyspace\r\ndb0:keys=1,expires=0,avg_ttl=0\r\n"), nil, nil
	case cmd == "DBSIZE":
		return []byte("1\n"), nil, nil
	case strings.HasPrefix(cmd, "SCAN "):
		return []byte(`["0",["a"]]`), nil, nil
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
	case strings.HasPrefix(cmd, "EXISTS "):
		return []byte("0\n"), nil, nil
	case strings.HasPrefix(cmd, "DEL "):
		return []byte("1\n"), nil, nil
	default:
		return []byte("OK\n"), nil, nil
	}
}

func saveTestRemoteConnection(t *testing.T, root, id, password string) {
	t.Helper()
	rec := redisConnectionRecord{
		ID: id, Name: "Remote " + id, Host: "10.0.0.5", Port: 6380,
		Password: password, CreatedAt: "2026-12-15T10:00:00Z",
	}
	if err := saveRedisConnections(root, []redisConnectionRecord{rec}); err != nil {
		t.Fatal(err)
	}
}

func assertRemoteCalls(t *testing.T, calls []agentRedisFakeCall, password string, db int) {
	t.Helper()
	if len(calls) == 0 {
		t.Fatal("no redis-cli calls recorded")
	}
	for _, call := range calls {
		if len(call.args) < 4 || call.args[0] != "-h" || call.args[1] != "10.0.0.5" ||
			call.args[2] != "-p" || call.args[3] != "6380" {
			t.Fatalf("args = %v, want remote target", call.args)
		}
		if sliceContains(call.args, "-s") {
			t.Fatalf("remote call kept -s: %v", call.args)
		}
		if db >= 0 {
			want := []string{}
			if db > 0 {
				want = []string{"-n", strconv.Itoa(db)}
			}
			if len(want) > 0 {
				if len(call.args) < 8 || call.args[4] != want[0] || call.args[5] != want[1] ||
					call.args[6] != "-e" || call.args[7] != "--no-auth-warning" {
					t.Fatalf("args = %v, want -n %d before -e", call.args, db)
				}
			} else if sliceContains(call.args, "-n") {
				t.Fatalf("db0 call carried -n: %v", call.args)
			}
		}
		if password == "" {
			if len(call.env) != 1 || call.env[0] != "LC_ALL=C" {
				t.Fatalf("no-password env = %v", call.env)
			}
		} else if len(call.env) != 2 || call.env[0] != "REDISCLI_AUTH="+password ||
			call.env[1] != "LC_ALL=C" {
			t.Fatalf("env = %v, want remote auth", call.env)
		}
	}
}

func TestAgentRedisRemoteTargetReads(t *testing.T) {
	exec := &agentRedisFakeExec{fn: func(args []string, _ []string) ([]byte, []byte, error) {
		return remoteTargetReplies(args)
	}}
	env := newRedisConnTestEnv(t, exec)
	saveTestRemoteConnection(t, env.root, "rem", "rempw")
	ctx := context.Background()
	from := 0
	check := func(db int) {
		t.Helper()
		assertRemoteCalls(t, exec.calls[from:], "rempw", db)
		from = len(exec.calls)
	}
	status, err := env.mgr.Status(ctx, 0, "rem")
	if err != nil || status.Version != "7.2.4" || status.Socket != "" || status.DBSize != 1 {
		t.Fatalf("remote status = %+v err=%v", status, err)
	}
	check(0)
	scan, err := env.mgr.Scan(ctx, 2, "rem", "user:*", "0")
	if err != nil || len(scan.Keys) != 1 || scan.Keys[0] != "a" {
		t.Fatalf("remote scan = %+v err=%v", scan, err)
	}
	check(2)
	value, err := env.mgr.Value(ctx, 3, "rem", "k")
	if err != nil || value.Type != "string" || value.Value != "v" {
		t.Fatalf("remote value = %+v err=%v", value, err)
	}
	check(3)
	localFrom := len(exec.calls)
	if _, err := env.mgr.Status(ctx, 0, ""); err != nil {
		t.Fatalf("local status: %v", err)
	}
	for _, call := range exec.calls[localFrom:] {
		if call.args[0] != "-s" || sliceContains(call.args, "-h") {
			t.Fatalf("local call args = %v", call.args)
		}
		if !sliceContains(call.env, "REDISCLI_AUTH=localpw") {
			t.Fatalf("local env = %v", call.env)
		}
	}
}

func TestAgentRedisRemoteTargetWrites(t *testing.T) {
	exec := &agentRedisFakeExec{fn: func(args []string, _ []string) ([]byte, []byte, error) {
		return remoteTargetReplies(args)
	}}
	env := newRedisConnTestEnv(t, exec)
	saveTestRemoteConnection(t, env.root, "rem", "rempw")
	ctx := context.Background()
	from := 0
	check := func(db int) {
		t.Helper()
		assertRemoteCalls(t, exec.calls[from:], "rempw", db)
		from = len(exec.calls)
	}
	val := "v"
	created, err := env.mgr.Create(ctx, 4, "rem", protocol.RedisKeyWriteRequest{
		Key: "k", Type: "string", TTLSeconds: 0, Value: &val,
	})
	if err != nil || created.Key != "k" {
		t.Fatalf("remote create = %+v err=%v", created, err)
	}
	check(4)
	deleted, err := env.mgr.DeleteKeys(ctx, 5, "rem", protocol.RedisDeleteKeysRequest{
		Keys: []string{"a"}, Confirm: redisctl.RedisConfirmDelete,
	})
	if err != nil || deleted.Deleted != 1 {
		t.Fatalf("remote delete = %+v err=%v", deleted, err)
	}
	check(5)
	flushed, err := env.mgr.Flush(ctx, 6, "rem", redisctl.RedisConfirmFlush)
	if err != nil || !flushed.Flushed || flushed.DB != 6 {
		t.Fatalf("remote flush = %+v err=%v", flushed, err)
	}
	check(6)
}

func TestAgentRedisRemoteTargetNoPassword(t *testing.T) {
	exec := &agentRedisFakeExec{fn: func(args []string, _ []string) ([]byte, []byte, error) {
		return remoteTargetReplies(args)
	}}
	env := newRedisConnTestEnv(t, exec)
	saveTestRemoteConnection(t, env.root, "open", "")
	if _, err := env.mgr.Scan(context.Background(), 0, "open", "*", "0"); err != nil {
		t.Fatal(err)
	}
	assertRemoteCalls(t, exec.calls, "", 0)
}

func TestAgentRedisUnknownConnTargets(t *testing.T) {
	exec := &agentRedisFakeExec{}
	env := newRedisConnTestEnv(t, exec)
	ctx := context.Background()
	checks := []func() error{
		func() error { _, err := env.mgr.Status(ctx, 0, "missing"); return err },
		func() error { _, err := env.mgr.Scan(ctx, 0, "missing", "*", "0"); return err },
		func() error { _, err := env.mgr.Value(ctx, 0, "missing", "k"); return err },
		func() error { _, err := env.mgr.Flush(ctx, 0, "missing", redisctl.RedisConfirmFlush); return err },
		func() error { _, err := env.mgr.Backup(ctx, "missing"); return err },
		func() error { _, err := env.mgr.ListBackups(ctx, "missing"); return err },
		func() error { _, err := env.mgr.DeleteBackup(ctx, "missing", "x", "x"); return err },
		func() error { _, _, err := env.mgr.OpenBackup(ctx, "missing", "x"); return err },
	}
	for i, check := range checks {
		if err := check(); redisctl.CodeOf(err) != protocol.CodeRedisConnectionNotFound {
			t.Fatalf("check %d code = %s err=%v", i, redisctl.CodeOf(err), err)
		}
	}
	if len(exec.calls) != 0 {
		t.Fatalf("unknown conn reached redis-cli: %+v", exec.calls)
	}
}

func TestAgentRedisRemoteBackupLifecycle(t *testing.T) {
	exec := &agentRedisFakeExec{fn: func(args []string, _ []string) ([]byte, []byte, error) {
		return remoteTargetReplies(args)
	}}
	env := newRedisConnTestEnv(t, exec)
	saveTestRemoteConnection(t, env.root, "rem", "rempw")
	ctx := context.Background()
	backup, err := env.mgr.Backup(ctx, "rem")
	if err != nil {
		t.Fatal(err)
	}
	if backup.Name != "redis-20261215-100000.rdb" || backup.Size != 16 || backup.SHA256 == "" {
		t.Fatalf("backup = %+v", backup)
	}
	if len(exec.calls) != 1 {
		t.Fatalf("backup calls = %+v", exec.calls)
	}
	call := exec.calls[0]
	if len(call.args) < 4 || call.args[0] != "-h" || call.args[1] != "10.0.0.5" ||
		call.args[2] != "-p" || call.args[3] != "6380" || !sliceContains(call.args, "--rdb") ||
		sliceContains(call.args, "-s") || sliceContains(call.args, "-n") {
		t.Fatalf("backup args = %v", call.args)
	}
	if !sliceContains(call.env, "REDISCLI_AUTH=rempw") {
		t.Fatalf("backup env = %v", call.env)
	}
	path := filepath.Join(env.root, "state", "backups", "redis", backup.Name)
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("backup file missing: %v", err)
	}

	list, err := env.mgr.ListBackups(ctx, "rem")
	if err != nil || list.Count != 1 || list.Backups[0].Name != backup.Name {
		t.Fatalf("list = %+v err=%v", list, err)
	}
	file, info, err := env.mgr.OpenBackup(ctx, "rem", backup.Name)
	if err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	if info.Size() != backup.Size {
		t.Fatalf("open size = %d", info.Size())
	}
	if _, err := env.mgr.DeleteBackup(ctx, "rem", backup.Name, "wrong"); redisctl.CodeOf(err) != protocol.CodeRedisConfirmInvalid {
		t.Fatalf("wrong confirm code = %s", redisctl.CodeOf(err))
	}
	result, err := env.mgr.DeleteBackup(ctx, "rem", backup.Name, backup.Name)
	if err != nil || !result.Deleted {
		t.Fatalf("delete = %+v err=%v", result, err)
	}
	if _, _, err := env.mgr.OpenBackup(ctx, "rem", backup.Name); redisctl.CodeOf(err) != protocol.CodeRedisBackupNotFound {
		t.Fatalf("open after delete code = %s", redisctl.CodeOf(err))
	}
}
