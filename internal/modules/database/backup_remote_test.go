package database

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	bkp "saopanel/internal/backup"
	"saopanel/internal/storage"
)

func TestEnsureServerBackupLocalDownloadsVerified(t *testing.T) {
	remoteRoot := t.TempDir()
	remote, err := bkp.NewRemote(storage.Config{
		Provider: "local", Enabled: true, Local: storage.LocalConfig{Root: remoteRoot},
		AutoUpload: true, RetentionDays: 30,
	})
	if err != nil || remote == nil {
		t.Fatalf("new remote: %v", err)
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "backup.sql")
	if err := os.WriteFile(source, []byte("select 1;\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	key, err := bkp.DatabaseServerRemoteKey("mariadb", "appdb", "backup.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := remote.UploadFile(context.Background(), source, key); err != nil {
		t.Fatal(err)
	}
	_, sha, err := bkp.FileDigest(source)
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "restored.sql")
	m := New(Deps{Remote: remote})
	entry := &ServerBackup{ServerID: "mariadb", DatabaseName: "appdb", BackupName: "backup.sql",
		RemoteKey: key, SHA256: sha, State: serverBackupStateReady}
	if err := m.ensureServerBackupLocal(context.Background(), entry, dest); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != "select 1;\n" {
		t.Fatalf("download=%q err=%v", got, err)
	}
}

func TestEnsureServerBackupLocalRefusesDirectory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "backup.sql")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	m := New(Deps{})
	err := m.ensureServerBackupLocal(context.Background(), &ServerBackup{}, path)
	if codeOf(err) != CodeBackupInvalid {
		t.Fatalf("err=%v code=%s", err, codeOf(err))
	}
}
