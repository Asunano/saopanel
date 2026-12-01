package site

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/backup"
	"saopanel/internal/storage"
)

type recordingBackupStore struct {
	BackupStore
	uploadedID string
	provider   string
	key        string
	remoteErr  string
}

func (r *recordingBackupStore) MarkBackupUploaded(_ context.Context, id, provider, key string, _ time.Time) error {
	r.uploadedID, r.provider, r.key = id, provider, key
	return nil
}

func (r *recordingBackupStore) MarkBackupRemoteError(_ context.Context, id, message string) error {
	r.uploadedID, r.remoteErr = id, message
	return nil
}

type failingProvider struct{}

func (failingProvider) Name() string { return "failing" }
func (failingProvider) Put(context.Context, string, io.Reader, int64) error {
	return errors.New("provider unavailable")
}
func (failingProvider) Get(context.Context, string, io.Writer) error {
	return errors.New("unavailable")
}
func (failingProvider) Stat(context.Context, string) (storage.Object, error) {
	return storage.Object{}, errors.New("unavailable")
}
func (failingProvider) List(context.Context, string) ([]storage.Object, error) {
	return nil, errors.New("unavailable")
}
func (failingProvider) Delete(context.Context, string) error { return errors.New("unavailable") }

func remoteTestArchive(t *testing.T) (string, *backup.Remote) {
	t.Helper()
	root := t.TempDir()
	r, err := backup.NewRemote(storage.Config{
		Provider: "local", Enabled: true, Local: storage.LocalConfig{Root: root},
		AutoUpload: true, RetentionDays: 30, Keep: 7,
	})
	if err != nil || r == nil {
		t.Fatalf("new remote: %v", err)
	}
	dir := t.TempDir()
	archive := filepath.Join(dir, "b1.tar.gz")
	if err := os.WriteFile(archive, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archive+".manifest.json", []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	return archive, r
}

func TestUploadBackupRemoteRecordsSuccess(t *testing.T) {
	archive, remote := remoteTestArchive(t)
	store := &recordingBackupStore{}
	m := New(Deps{Remote: remote})
	m.uploadBackupToRemote(context.Background(), store, "b1", "blog", archive)
	if store.uploadedID != "b1" || store.key != "site/blog/b1.tar.gz" || store.provider != "local" {
		t.Fatalf("store=%+v", store)
	}
	if _, err := remote.Provider.Stat(context.Background(), store.key); err != nil {
		t.Fatalf("remote object missing: %v", err)
	}
}

func TestUploadBackupRemoteFailureKeepsLocal(t *testing.T) {
	archive, _ := remoteTestArchive(t)
	store := &recordingBackupStore{}
	m := New(Deps{Remote: &backup.Remote{Provider: failingProvider{}, AutoUpload: true, MaxBytes: 1 << 20}})
	m.uploadBackupToRemote(context.Background(), store, "b1", "blog", archive)
	if store.remoteErr == "" {
		t.Fatal("remote failure was not recorded")
	}
	if _, err := os.Stat(archive); err != nil {
		t.Fatalf("local archive removed: %v", err)
	}
}

func TestUploadBackupRemoteHonorsAutoUploadFalse(t *testing.T) {
	archive, remote := remoteTestArchive(t)
	remote.AutoUpload = false
	store := &recordingBackupStore{}
	m := New(Deps{Remote: remote})
	m.uploadBackupToRemote(context.Background(), store, "b1", "blog", archive)
	if store.uploadedID != "" || store.remoteErr != "" {
		t.Fatalf("store=%+v", store)
	}
	if _, err := remote.Provider.Stat(context.Background(), "site/blog/b1.tar.gz"); err != storage.ErrNotFound {
		t.Fatalf("object uploaded despite auto_upload=false: %v", err)
	}
}
