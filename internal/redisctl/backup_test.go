package redisctl

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

func TestBackupNameAndPathValidation(t *testing.T) {
	if got, want := BackupDir("/opt/saopanel"), filepath.Join("/opt/saopanel", "state", "backups", "redis"); got != want {
		t.Fatalf("backup dir = %q, want %q", got, want)
	}
	now := time.Date(2026, 11, 29, 12, 34, 56, 0, time.UTC)
	if got := BackupName(now); got != "redis-20261129-123456.rdb" {
		t.Fatalf("name = %q", got)
	}
	for _, name := range []string{
		"redis-20261129-123456.rdb",
		"redis-00000000-000000.rdb",
	} {
		if err := ValidateBackupName(name); err != nil {
			t.Fatalf("valid name %q: %v", name, err)
		}
	}
	for _, name := range []string{
		"", "../redis-20261129-123456.rdb", "redis-20261129-123456.rdb/",
		"redis-20261129-123456.rdb.tmp", "redis-2026-123456.rdb",
		`redis-20261129-123456.rdb\..\x`, "other-20261129-123456.rdb",
	} {
		if err := ValidateBackupName(name); CodeOf(err) != protocol.CodeRedisBackupInvalid {
			t.Fatalf("invalid name %q code = %s", name, CodeOf(err))
		}
	}
	dir := t.TempDir()
	if _, err := BackupPath(dir, "../escape.rdb"); CodeOf(err) != protocol.CodeRedisBackupInvalid {
		t.Fatalf("traversal code = %s", CodeOf(err))
	}
	path, err := BackupPath(dir, "redis-20261129-123456.rdb")
	if err != nil || filepath.Dir(path) != filepath.Clean(dir) {
		t.Fatalf("path = %q err = %v", path, err)
	}
}

func TestListBackupsSkipsInvalidAndSymlinkEntries(t *testing.T) {
	dir := t.TempDir()
	valid := filepath.Join(dir, "redis-20261129-123456.rdb")
	if err := os.WriteFile(valid, []byte("REDIS0011"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "redis-20261129-123457.rdb")
	if err := os.Symlink(valid, link); err != nil {
		t.Logf("symlink unavailable: %v", err)
	}
	backups, err := ListBackups(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 1 || backups[0].Name != filepath.Base(valid) || backups[0].Size != 9 {
		t.Fatalf("backups = %+v", backups)
	}
}

func TestOpenBackupRejectsTraversalSymlinkAndEmpty(t *testing.T) {
	dir := t.TempDir()
	name := "redis-20261129-123456.rdb"
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("REDIS0011"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, info, err := OpenBackup(dir, name)
	if err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	if info.Size() != 9 {
		t.Fatalf("size = %d", info.Size())
	}
	if _, _, err := OpenBackup(dir, "../escape.rdb"); CodeOf(err) != protocol.CodeRedisBackupInvalid {
		t.Fatalf("traversal code = %s", CodeOf(err))
	}
	empty := filepath.Join(dir, "redis-20261129-123458.rdb")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := OpenBackup(dir, filepath.Base(empty)); CodeOf(err) != protocol.CodeRedisBackupInvalid {
		t.Fatalf("empty code = %s", CodeOf(err))
	}
	link := filepath.Join(dir, "redis-20261129-123459.rdb")
	if err := os.Symlink(path, link); err != nil {
		t.Logf("symlink unavailable: %v", err)
		return
	}
	if _, _, err := OpenBackup(dir, filepath.Base(link)); CodeOf(err) != protocol.CodeRedisBackupInvalid {
		t.Fatalf("symlink code = %s", CodeOf(err))
	}
}

func TestListBackupsRejectsSymlinkedDirectory(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "redis")
	if err := os.Symlink(real, link); err != nil {
		t.Logf("symlink unavailable: %v", err)
		return
	}
	if _, err := ListBackups(link); CodeOf(err) != protocol.CodeRedisBackupInvalid {
		t.Fatalf("code = %s err = %v", CodeOf(err), err)
	}
	if _, _, err := OpenBackup(link, "redis-20261129-120000.rdb"); CodeOf(err) != protocol.CodeRedisBackupInvalid {
		t.Fatalf("open code = %s err = %v", CodeOf(err), err)
	}
}

func TestVerifyBackupChecksMagicAndHash(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.rdb")
	if err := os.WriteFile(good, []byte("REDIS0011payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	size, sum, err := VerifyBackup(good)
	if err != nil || size != 16 || len(sum) != 64 {
		t.Fatalf("size=%d sum=%q err=%v", size, sum, err)
	}
	bad := filepath.Join(dir, "bad.rdb")
	if err := os.WriteFile(bad, []byte("<html>error</html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := VerifyBackup(bad); CodeOf(err) != protocol.CodeRedisBackupFailed {
		t.Fatalf("bad code = %s", CodeOf(err))
	}
}
