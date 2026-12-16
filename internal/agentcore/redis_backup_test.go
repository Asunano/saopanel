package agentcore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"saopanel/internal/redisctl"
	"saopanel/pkg/protocol"
)

type backupFakeExecutor struct {
	content []byte
	fail    bool
	calls   []string
}

func (f *backupFakeExecutor) Run(_ context.Context, name string, args []string, env []string) (
	[]byte, []byte, error) {
	f.calls = append(f.calls, strings.Join(args, " "))
	if f.fail {
		return nil, []byte("rdb failed"), errFakeBackup
	}
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--rdb" {
			if err := os.WriteFile(args[i+1], f.content, 0o600); err != nil {
				return nil, nil, err
			}
			return nil, nil, nil
		}
	}
	return nil, nil, nil
}

var errFakeBackup = &redisTestError{code: protocol.CodeRedisError}

func newBackupTestAgent(t *testing.T, content []byte) (*agentRedis, string, *backupFakeExecutor) {
	t.Helper()
	dir := t.TempDir()
	cli := filepath.Join(dir, "redis-cli")
	if err := os.WriteFile(cli, []byte("fake"), 0o700); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(dir, "redis.pass")
	if err := os.WriteFile(secret, []byte("s3cr3t\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	exec := &backupFakeExecutor{content: content}
	client := redisctl.NewClient(redisctl.Options{
		CLI: cli, Socket: filepath.Join(dir, "redis.sock"),
		SecretPath: secret, Executor: exec,
	})
	root := filepath.Join(dir, "root")
	now := time.Date(2026, 12, 1, 2, 3, 4, 0, time.UTC)
	mgr := &agentRedis{
		client: client, dataDir: root, now: func() time.Time { return now },
		lock:    &sync.Mutex{},
		publish: func(string, string) error { return nil },
	}
	return mgr, root, exec
}

func TestAgentRedisBackupCreateListOpenDelete(t *testing.T) {
	const content = "REDIS0011payload"
	mgr, root, exec := newBackupTestAgent(t, []byte(content))
	ctx := context.Background()

	backup, err := mgr.Backup(ctx, "")
	if err != nil {
		t.Fatalf("backup: %v", err)
	}
	sum := sha256.Sum256([]byte(content))
	if backup.Name != "redis-20261201-020304.rdb" || backup.Size != int64(len(content)) ||
		backup.SHA256 != hex.EncodeToString(sum[:]) ||
		backup.CreatedAt != time.Date(2026, 12, 1, 2, 3, 4, 0, time.UTC) {
		t.Fatalf("backup = %+v", backup)
	}
	path := filepath.Join(root, "state", "backups", "redis", backup.Name)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Fatalf("backup file info = %v err = %v", info, err)
	}
	if len(exec.calls) != 1 || !strings.Contains(exec.calls[0], "--rdb ") {
		t.Fatalf("exec calls = %v", exec.calls)
	}

	list, err := mgr.ListBackups(ctx, "")
	if err != nil || list.Count != 1 || len(list.Backups) != 1 || list.Backups[0].Name != backup.Name ||
		list.Backups[0].Size != backup.Size {
		t.Fatalf("list = %+v err = %v", list, err)
	}

	file, fileInfo, err := mgr.OpenBackup(ctx, "", backup.Name)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer file.Close()
	if fileInfo.Size() != backup.Size {
		t.Fatalf("open size = %d", fileInfo.Size())
	}

	if _, err := mgr.DeleteBackup(ctx, "", backup.Name, "wrong"); redisctl.CodeOf(err) != protocol.CodeRedisConfirmInvalid {
		t.Fatalf("wrong confirm code = %s err=%v", redisctl.CodeOf(err), err)
	}
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("wrong confirm removed the backup: %v", err)
	}
	res, err := mgr.DeleteBackup(ctx, "", backup.Name, backup.Name)
	if err != nil || !res.Deleted {
		t.Fatalf("delete = %+v err = %v", res, err)
	}
	if _, _, err := mgr.OpenBackup(ctx, "", backup.Name); redisctl.CodeOf(err) != protocol.CodeRedisBackupNotFound {
		t.Fatalf("open after delete code = %s err=%v", redisctl.CodeOf(err), err)
	}
}

func TestAgentRedisBackupFailures(t *testing.T) {
	ctx := context.Background()
	mgr, root, exec := newBackupTestAgent(t, []byte("not-an-rdb"))
	if _, err := mgr.Backup(ctx, ""); redisctl.CodeOf(err) != protocol.CodeRedisBackupFailed {
		t.Fatalf("bad RDB code = %s err=%v", redisctl.CodeOf(err), err)
	}
	assertNoBackupTemp(t, filepath.Join(root, "state", "backups", "redis"))

	mgr, root, exec = newBackupTestAgent(t, []byte("REDIS0011payload"))
	exec.fail = true
	if _, err := mgr.Backup(ctx, ""); redisctl.CodeOf(err) != protocol.CodeRedisError {
		t.Fatalf("executor failure code = %s err=%v", redisctl.CodeOf(err), err)
	}
	assertNoBackupTemp(t, filepath.Join(root, "state", "backups", "redis"))

	mgr, root, _ = newBackupTestAgent(t, []byte("REDIS0011payload"))
	mgr.publish = func(string, string) error {
		return redisctl.Coded(protocol.CodeRedisBackupFailed, "chown failed")
	}
	if _, err := mgr.Backup(ctx, ""); redisctl.CodeOf(err) != protocol.CodeRedisBackupFailed {
		t.Fatalf("publish failure code = %s err=%v", redisctl.CodeOf(err), err)
	}
	assertNoBackupTemp(t, filepath.Join(root, "state", "backups", "redis"))

	mgr, _, _ = newBackupTestAgent(t, []byte("REDIS0011payload"))
	mgr.lock.Lock()
	_, err := mgr.Backup(ctx, "")
	mgr.lock.Unlock()
	if redisctl.CodeOf(err) != protocol.CodeRedisBusy {
		t.Fatalf("busy code = %s err=%v", redisctl.CodeOf(err), err)
	}
}

func assertNoBackupTemp(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".redis-") || strings.HasSuffix(entry.Name(), ".rdb") {
			t.Fatalf("failed backup left %s", entry.Name())
		}
	}
}

func TestAgentRedisRemoteReadConnRejected(t *testing.T) {
	mgr, _, _ := newBackupTestAgent(t, nil)
	ctx := context.Background()
	checks := []struct {
		name string
		call func() error
	}{
		{"status", func() error { _, err := mgr.Status(ctx, 0, "remote"); return err }},
		{"scan", func() error { _, err := mgr.Scan(ctx, 0, "remote", "*", "0"); return err }},
		{"value", func() error { _, err := mgr.Value(ctx, 0, "remote", "k"); return err }},
		{"list", func() error { _, err := mgr.ListBackups(ctx, "remote"); return err }},
		{"openBackup", func() error { _, _, err := mgr.OpenBackup(ctx, "remote", "x"); return err }},
	}
	for _, tc := range checks {
		if err := tc.call(); redisctl.CodeOf(err) != protocol.CodeRedisConnectionNotFound {
			t.Fatalf("%s remote code = %s err=%v", tc.name, redisctl.CodeOf(err), err)
		}
	}
}

func TestAgentRedisRemoteWriteConnRejected(t *testing.T) {
	mgr, _, _ := newBackupTestAgent(t, nil)
	ctx := context.Background()
	checks := []struct {
		name string
		call func() error
	}{
		{"create", func() error {
			_, err := mgr.Create(ctx, 0, "remote", protocol.RedisKeyWriteRequest{})
			return err
		}},
		{"update", func() error {
			_, err := mgr.Update(ctx, 0, "remote", protocol.RedisKeyWriteRequest{})
			return err
		}},
		{"delete", func() error {
			_, err := mgr.DeleteKeys(ctx, 0, "remote", protocol.RedisDeleteKeysRequest{})
			return err
		}},
		{"expire", func() error {
			_, err := mgr.Expire(ctx, 0, "remote", protocol.RedisExpireRequest{})
			return err
		}},
		{"flush", func() error { _, err := mgr.Flush(ctx, 0, "remote", ""); return err }},
		{"backup", func() error { _, err := mgr.Backup(ctx, "remote"); return err }},
		{"deleteBackup", func() error {
			_, err := mgr.DeleteBackup(ctx, "remote", "x", "x")
			return err
		}},
	}
	for _, tc := range checks {
		if err := tc.call(); redisctl.CodeOf(err) != protocol.CodeRedisConnectionNotFound {
			t.Fatalf("%s remote code = %s err=%v", tc.name, redisctl.CodeOf(err), err)
		}
	}
}
