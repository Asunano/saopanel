package site

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/paths"
)

func backupRow(id, siteID string) Backup {
	return Backup{
		ID: id, SiteID: siteID, Node: "local", State: BackupCreating,
		Path:     filepath.Join(paths.Backups(), siteID, id+".tar.gz"),
		SiteJSON: SiteSnapshot(Site{ID: siteID, Name: siteID, Root: paths.SiteRoot(siteID)}),
		Conf:     "server { " + siteID + "; }",
		Actor:    "admin", Tool: "site.backup",
		CreatedAt: time.Now().UTC(),
	}
}

func TestBackupCatalogRoundTrip(t *testing.T) {
	st := newVersionStore(t)
	ctx := context.Background()
	row := backupRow("b1", "blog")
	if err := st.InsertBackup(ctx, row); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetBackup(ctx, "b1")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != BackupCreating || got.Conf != row.Conf || got.SiteJSON == "" {
		t.Fatalf("row = %+v", got)
	}
	if err := st.MarkBackupReady(ctx, "b1", 123, "sha", "confsha", "filesha", 2, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	got, err = st.GetBackup(ctx, "b1")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != BackupReady || got.SizeBytes != 123 || got.FilesCount != 2 {
		t.Fatalf("ready row = %+v", got)
	}
	list, err := st.ListBackups(ctx, "blog")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != "b1" {
		t.Fatalf("list = %+v", list)
	}
	if err := st.MarkBackupDeleted(ctx, "b1", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	list, err = st.ListBackups(ctx, "blog")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("deleted row still listed: %+v", list)
	}
}

func TestBackupFailureAndReadyRetention(t *testing.T) {
	st := newVersionStore(t)
	ctx := context.Background()
	for _, id := range []string{"b1", "b2", "b3"} {
		if err := st.InsertBackup(ctx, backupRow(id, "blog")); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.MarkBackupFailed(ctx, "b1", "disk full", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkBackupReady(ctx, "b2", 1, "s2", "c2", "f2", 1, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkBackupReady(ctx, "b3", 1, "s3", "c3", "f3", 1, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	ready, err := st.ReadyBackups(ctx, "blog")
	if err != nil {
		t.Fatal(err)
	}
	if len(ready) != 2 || ready[0].ID != "b3" || ready[1].ID != "b2" {
		t.Fatalf("ready = %+v", ready)
	}
	failed, err := st.GetBackup(ctx, "b1")
	if err != nil {
		t.Fatal(err)
	}
	if failed.State != BackupFailed || failed.Message != "disk full" {
		t.Fatalf("failed = %+v", failed)
	}
}
