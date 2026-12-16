package databaserepo_test

// The backup catalogue: no resource_version, a queued default, the state write
// and the delete that does not touch the archive file.

import (
	"context"
	"testing"
	"time"

	"saopanel/internal/core/databaserepo"
)

// TestCreateBackupStoresDefinition pins the artifact fields and the repository
// owned ones: node_id and created_at. There is no resource_version to check
// because a dump row does not have one.
func TestCreateBackupStoresDefinition(t *testing.T) {
	r, db, _ := newRepo(t)
	ctx := context.Background()
	mustCreateServer(t, r, "mariadb")
	dbRow := mustCreateDatabase(t, r, "mariadb", "appdb")

	in := sampleBackup(dbRow.ID+":nightly.sql", dbRow.ID, "nightly.sql")
	in.State = "" // the caller has not started it yet
	out, err := r.CreateBackup(ctx, in)
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}
	if out.ID != "mariadb:appdb:nightly.sql" {
		t.Errorf("ID = %q, want the caller's id", out.ID)
	}
	if out.State != databaserepo.BackupQueued {
		t.Errorf("State = %q, want queued", out.State)
	}
	if !out.CreatedAt.Equal(clockStart) {
		t.Errorf("CreatedAt = %v, want the injected %v", out.CreatedAt, clockStart)
	}

	stored, err := r.GetBackup(ctx, out.ID)
	if err != nil {
		t.Fatalf("get backup: %v", err)
	}
	if stored.DatabaseID != dbRow.ID || stored.Name != "nightly.sql" ||
		stored.Path != "state/backups/databases/"+dbRow.ID+"/nightly.sql" ||
		stored.SizeBytes != 1024 ||
		stored.SHA256 != "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" {
		t.Errorf("stored backup = %+v, want the artifact fields back verbatim", stored)
	}
	if n := countRows(t, db, "sp_database_backups"); n != 1 {
		t.Errorf("%d backup rows, want 1", n)
	}
	assertNodeID(t, db, "sp_database_backups", out.ID)
}

// TestCreateBackupKeepsExplicitState lets the dump service open a row in any
// documented state instead of forcing queued.
func TestCreateBackupKeepsExplicitState(t *testing.T) {
	r, _, _ := newRepo(t)
	ctx := context.Background()
	mustCreateServer(t, r, "mariadb")
	dbRow := mustCreateDatabase(t, r, "mariadb", "appdb")

	out, err := r.CreateBackup(ctx, sampleBackup(dbRow.ID+":done.sql", dbRow.ID, "done.sql"))
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}
	if out.State != databaserepo.BackupReady {
		t.Errorf("State = %q, want ready", out.State)
	}
}

// TestCreateBackupRejectsBadInput covers the fields a catalogue row must state.
func TestCreateBackupRejectsBadInput(t *testing.T) {
	valid := func() databaserepo.Backup {
		b := sampleBackup("mariadb:appdb:x.sql", "mariadb:appdb", "x.sql")
		return b
	}
	cases := []struct {
		name   string
		mutate func(*databaserepo.Backup)
	}{
		{"missing id", func(b *databaserepo.Backup) { b.ID = "" }},
		{"id with a slash", func(b *databaserepo.Backup) { b.ID = "../x" }},
		{"missing database id", func(b *databaserepo.Backup) { b.DatabaseID = " " }},
		{"missing name", func(b *databaserepo.Backup) { b.Name = "" }},
		{"negative size", func(b *databaserepo.Backup) { b.SizeBytes = -1 }},
		{"unknown state", func(b *databaserepo.Backup) { b.State = "done" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, db, _ := newRepo(t)
			in := valid()
			tc.mutate(&in)
			if _, err := r.CreateBackup(context.Background(), in); err == nil {
				t.Fatal("create succeeded, want a validation error")
			}
			if n := countRows(t, db, "sp_database_backups"); n != 0 {
				t.Errorf("%d backup rows after a rejected create, want 0", n)
			}
		})
	}
}

// TestCreateBackupDuplicateIsErrExists keeps a repeated id a conflict.
func TestCreateBackupDuplicateIsErrExists(t *testing.T) {
	r, db, _ := newRepo(t)
	ctx := context.Background()
	mustCreateServer(t, r, "mariadb")
	dbRow := mustCreateDatabase(t, r, "mariadb", "appdb")
	mustCreateBackup(t, r, dbRow.ID, "nightly.sql")

	dup := sampleBackup(dbRow.ID+":nightly.sql", dbRow.ID, "nightly-2.sql")
	_, err := r.CreateBackup(ctx, dup)
	wantErr(t, err, databaserepo.ErrExists)
	if n := countRows(t, db, "sp_database_backups"); n != 1 {
		t.Errorf("%d backup rows after a duplicate, want 1", n)
	}
}

// TestListBackupsNewestFirst pins the order the download list shows.
func TestListBackupsNewestFirst(t *testing.T) {
	r, _, clk := newRepo(t)
	ctx := context.Background()
	mustCreateServer(t, r, "mariadb")
	dbRow := mustCreateDatabase(t, r, "mariadb", "appdb")
	mustCreateBackup(t, r, dbRow.ID, "old.sql")
	clk.Advance(time.Minute)
	mustCreateBackup(t, r, dbRow.ID, "new.sql")

	list, err := r.ListBackups(ctx, dbRow.ID)
	if err != nil {
		t.Fatalf("list backups: %v", err)
	}
	if len(list) != 2 || list[0].Name != "new.sql" || list[1].Name != "old.sql" {
		t.Errorf("backups = %+v, want new.sql then old.sql", list)
	}
}

// TestGetBackupNotFound keeps an unknown id a typed 404.
func TestGetBackupNotFound(t *testing.T) {
	r, _, _ := newRepo(t)
	_, err := r.GetBackup(context.Background(), "ghost")
	wantErr(t, err, databaserepo.ErrNotFound)
}

// TestCreateBackupAcceptsNoPath keeps a queued row creatable before the dump
// job has named its archive: the executor derives the file from the id.
func TestCreateBackupAcceptsNoPath(t *testing.T) {
	r, _, _ := newRepo(t)
	ctx := context.Background()
	mustCreateServer(t, r, "mariadb")
	dbRow := mustCreateDatabase(t, r, "mariadb", "appdb")
	in := sampleBackup(dbRow.ID+":queued.sql", dbRow.ID, "queued.sql")
	in.Path, in.SizeBytes, in.SHA256, in.State = "", 0, "", ""
	out, err := r.CreateBackup(ctx, in)
	if err != nil {
		t.Fatalf("create backup without a path: %v", err)
	}
	if out.Path != "" || out.State != databaserepo.BackupQueued {
		t.Fatalf("queued backup = %+v, want an empty path in queued", out)
	}
}

// TestSetBackupArtifactRecordsTheFile pins the later write: path, size and hash
// are replaced, the state and created_at are not, and a bad id or negative size
// is refused before SQL runs.
func TestSetBackupArtifactRecordsTheFile(t *testing.T) {
	r, db, _ := newRepo(t)
	ctx := context.Background()
	mustCreateServer(t, r, "mariadb")
	dbRow := mustCreateDatabase(t, r, "mariadb", "appdb")
	in := sampleBackup(dbRow.ID+":queued.sql", dbRow.ID, "queued.sql")
	in.Path, in.SizeBytes, in.SHA256, in.State = "", 0, "", ""
	backup, err := r.CreateBackup(ctx, in)
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}

	const digest = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	path := "state/backups/database/" + backup.ID + ".sql.gz"
	if err := r.SetBackupArtifact(ctx, backup.ID, path, 4096, digest); err != nil {
		t.Fatalf("set artifact: %v", err)
	}
	stored, err := r.GetBackup(ctx, backup.ID)
	if err != nil {
		t.Fatalf("get backup: %v", err)
	}
	if stored.Path != path || stored.SizeBytes != 4096 || stored.SHA256 != digest {
		t.Fatalf("stored backup = %+v, want the artifact fields", stored)
	}
	if stored.State != databaserepo.BackupQueued {
		t.Errorf("State = %q, want the artifact write to leave it queued", stored.State)
	}
	if !stored.CreatedAt.Equal(backup.CreatedAt) {
		t.Errorf("CreatedAt moved to %v, want %v", stored.CreatedAt, backup.CreatedAt)
	}
	if n := countRows(t, db, "sp_database_backups"); n != 1 {
		t.Errorf("%d backup rows, want 1", n)
	}

	if err := r.SetBackupArtifact(ctx, backup.ID, "  ", 1, digest); err == nil {
		t.Error("empty path accepted")
	}
	if err := r.SetBackupArtifact(ctx, backup.ID, path, -1, digest); err == nil {
		t.Error("negative size accepted")
	}
	wantErr(t, r.SetBackupArtifact(ctx, "ghost", path, 1, digest), databaserepo.ErrNotFound)
}

// TestSetBackupState walks one dump through queued/running/ready and refuses an
// unknown state without touching the row.
func TestSetBackupState(t *testing.T) {
	r, _, _ := newRepo(t)
	ctx := context.Background()
	mustCreateServer(t, r, "mariadb")
	dbRow := mustCreateDatabase(t, r, "mariadb", "appdb")
	in := sampleBackup(dbRow.ID+":nightly.sql", dbRow.ID, "nightly.sql")
	in.State = ""
	backup, err := r.CreateBackup(ctx, in)
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}

	for _, state := range []databaserepo.BackupState{
		databaserepo.BackupRunning, databaserepo.BackupReady,
	} {
		if err := r.SetBackupState(ctx, backup.ID, state); err != nil {
			t.Fatalf("set state %s: %v", state, err)
		}
		stored, err := r.GetBackup(ctx, backup.ID)
		if err != nil {
			t.Fatalf("get backup: %v", err)
		}
		if stored.State != state {
			t.Errorf("State = %q, want %q", stored.State, state)
		}
	}

	if err := r.SetBackupState(ctx, backup.ID, "done"); err == nil {
		t.Fatal("unknown state accepted, want a validation error")
	}
	stored, err := r.GetBackup(ctx, backup.ID)
	if err != nil {
		t.Fatalf("get backup: %v", err)
	}
	if stored.State != databaserepo.BackupReady {
		t.Errorf("State after a rejected write = %q, want ready", stored.State)
	}

	err = r.SetBackupState(ctx, "ghost", databaserepo.BackupReady)
	wantErr(t, err, databaserepo.ErrNotFound)
}

// TestDeleteBackup removes the catalogue row only, and a repeated delete is a
// 404 rather than a silent success.
func TestDeleteBackup(t *testing.T) {
	r, db, _ := newRepo(t)
	ctx := context.Background()
	mustCreateServer(t, r, "mariadb")
	dbRow := mustCreateDatabase(t, r, "mariadb", "appdb")
	backup := mustCreateBackup(t, r, dbRow.ID, "nightly.sql")

	if err := r.DeleteBackup(ctx, backup.ID); err != nil {
		t.Fatalf("delete backup: %v", err)
	}
	if _, err := r.GetBackup(ctx, backup.ID); err == nil {
		t.Fatal("get after delete succeeded, want ErrNotFound")
	} else {
		wantErr(t, err, databaserepo.ErrNotFound)
	}
	if n := countRows(t, db, "sp_database_backups"); n != 0 {
		t.Errorf("%d backup rows after delete, want 0", n)
	}
	if err := r.DeleteBackup(ctx, backup.ID); err == nil {
		t.Fatal("repeated delete succeeded, want ErrNotFound")
	} else {
		wantErr(t, err, databaserepo.ErrNotFound)
	}
}
