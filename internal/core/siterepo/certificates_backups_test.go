package siterepo_test

// sp_site_certificates and sp_site_backups behaviour: the CRUD the read surface
// and the background workers share. Neither table has a resource version; the
// certificate's updated_at is its validator, and the backup's state is its own
// lifecycle, so the tests pin the timestamps and the soft delete.

import (
	"context"
	"testing"
	"time"

	"saopanel/internal/core/siterepo"
)

func sampleCertificate(clk *fakeClock) siterepo.Certificate {
	return siterepo.Certificate{
		SiteID:            "blog",
		PrimaryDomain:     "blog.example.com",
		Domains:           []string{"blog.example.com", "www.example.com"},
		Status:            "pending",
		NotBefore:         clk.Now(),
		NotAfter:          clk.Now().Add(90 * 24 * time.Hour),
		Serial:            "01",
		FingerprintSHA256: "abc123",
		IssuedAt:          clk.Now(),
	}
}

// TestCertificateCRUD covers insert-then-update of the single row per site,
// the node id the repository stamps, and the updated_at bump that makes the
// ETag change.
func TestCertificateCRUD(t *testing.T) {
	r, db, clk := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, "blog")

	if err := r.SaveCertificate(ctx, sampleCertificate(clk)); err != nil {
		t.Fatalf("save certificate: %v", err)
	}
	got, err := r.GetCertificate(ctx, "blog")
	if err != nil {
		t.Fatalf("get certificate: %v", err)
	}
	if got.NodeID != "n_test" || got.Status != "pending" {
		t.Errorf("certificate = node %q status %q", got.NodeID, got.Status)
	}
	if !got.NotAfter.Equal(clk.Now().Add(90 * 24 * time.Hour)) {
		t.Errorf("not_after = %v", got.NotAfter)
	}
	if len(got.Domains) != 2 || got.Domains[1] != "www.example.com" {
		t.Errorf("domains = %v", got.Domains)
	}
	if !got.UpdatedAt.Equal(clk.Now()) {
		t.Errorf("updated_at = %v, want %v", got.UpdatedAt, clk.Now())
	}
	assertDBNodeID(t, db, "sp_site_certificates", "blog", "n_test")

	clk.Advance(time.Hour)
	next := got
	next.Status = "issued"
	next.LastError = ""
	if err := r.SaveCertificate(ctx, next); err != nil {
		t.Fatalf("renew certificate: %v", err)
	}
	renewed, err := r.GetCertificate(ctx, "blog")
	if err != nil {
		t.Fatalf("get renewed: %v", err)
	}
	if renewed.Status != "issued" || !renewed.UpdatedAt.Equal(clk.Now()) {
		t.Errorf("renewed = %s at %v, want issued at %v", renewed.Status, renewed.UpdatedAt, clk.Now())
	}
	if renewed.UpdatedAt.Equal(got.UpdatedAt) {
		t.Error("updated_at did not move on a save")
	}

	list, err := r.ListCertificates(ctx)
	if err != nil {
		t.Fatalf("list certificates: %v", err)
	}
	if len(list) != 1 || list[0].SiteID != "blog" {
		t.Errorf("certificates = %+v", list)
	}
}

// TestCertificateValidationAndDelete keeps a status-less row out and makes a
// second delete a typed not-found.
func TestCertificateValidationAndDelete(t *testing.T) {
	r, _, clk := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, "blog")

	cert := sampleCertificate(clk)
	cert.Status = ""
	if err := r.SaveCertificate(ctx, cert); err == nil {
		t.Fatal("save without status succeeded")
	}
	if err := r.SaveCertificate(ctx, sampleCertificate(clk)); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := r.DeleteCertificate(ctx, "blog"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	_, err := r.GetCertificate(ctx, "blog")
	wantErr(t, err, siterepo.ErrNotFound)
	wantErr(t, r.DeleteCertificate(ctx, "blog"), siterepo.ErrNotFound)
}

func sampleBackup(id, siteID string) siterepo.Backup {
	return siterepo.Backup{
		ID:        id,
		SiteID:    siteID,
		Path:      "/srv/backups/" + siteID + "/" + id + ".tar.gz",
		SiteJSON:  `{"id":"` + siteID + `","resource_version":2}`,
		Conf:      "server { listen 80; }",
		SizeBytes: 4096,
		Actor:     "local-admin",
		Tool:      "sites.backup",
	}
}

// TestBackupCRUD covers insert, read, list and the node id; a backup starts in
// creating because its archive does not exist yet.
func TestBackupCRUD(t *testing.T) {
	r, db, clk := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, "blog")

	if err := r.InsertBackup(ctx, sampleBackup("b1", "blog")); err != nil {
		t.Fatalf("insert backup: %v", err)
	}
	got, err := r.GetBackup(ctx, "b1")
	if err != nil {
		t.Fatalf("get backup: %v", err)
	}
	if got.State != siterepo.BackupCreating || got.NodeID != "n_test" {
		t.Errorf("backup = state %q node %q", got.State, got.NodeID)
	}
	if !got.CreatedAt.Equal(clk.Now()) || got.FinishedAt != nil || got.DeletedAt != nil {
		t.Errorf("timestamps = created %v finished %v deleted %v",
			got.CreatedAt, got.FinishedAt, got.DeletedAt)
	}
	if got.SizeBytes != 4096 || got.Conf == "" {
		t.Errorf("payload = %+v", got)
	}
	assertDBNodeID(t, db, "sp_site_backups", "b1", "n_test")

	_, err = r.GetBackup(ctx, "missing")
	wantErr(t, err, siterepo.ErrNotFound)
	wantErr(t, r.InsertBackup(ctx, sampleBackup("b1", "blog")), siterepo.ErrExists)
}

// TestBackupListOrderAndStateUpdates pins newest-first listing and the state
// write: a nil finishedAt leaves the column alone.
func TestBackupListOrderAndStateUpdates(t *testing.T) {
	r, _, clk := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, "blog")
	if err := r.InsertBackup(ctx, sampleBackup("old", "blog")); err != nil {
		t.Fatalf("insert old: %v", err)
	}
	clk.Advance(time.Minute)
	if err := r.InsertBackup(ctx, sampleBackup("new", "blog")); err != nil {
		t.Fatalf("insert new: %v", err)
	}

	list, err := r.ListBackups(ctx, "blog")
	if err != nil {
		t.Fatalf("list backups: %v", err)
	}
	if len(list) != 2 || list[0].ID != "new" || list[1].ID != "old" {
		t.Fatalf("list = %+v, want new then old", list)
	}

	finished := clk.Now()
	if err := r.UpdateBackupState(ctx, "new", siterepo.BackupReady, "archived", &finished); err != nil {
		t.Fatalf("update state: %v", err)
	}
	got, err := r.GetBackup(ctx, "new")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.State != siterepo.BackupReady || got.Message != "archived" {
		t.Errorf("updated = %s %q", got.State, got.Message)
	}
	if got.FinishedAt == nil || !got.FinishedAt.Equal(finished) {
		t.Errorf("finished_at = %v, want %v", got.FinishedAt, finished)
	}

	// A later transition without a completion time must not erase the one it
	// already has.
	if err := r.UpdateBackupState(ctx, "new", siterepo.BackupError, "late error", nil); err != nil {
		t.Fatalf("second update: %v", err)
	}
	after, err := r.GetBackup(ctx, "new")
	if err != nil {
		t.Fatalf("get after second update: %v", err)
	}
	if after.FinishedAt == nil || !after.FinishedAt.Equal(finished) || after.Message != "late error" {
		t.Errorf("second update = %+v", after)
	}
	wantErr(t, r.UpdateBackupState(ctx, "missing", siterepo.BackupReady, "", nil), siterepo.ErrNotFound)
}

// TestDeleteBackupIsSoft pins the retirement: the row stays as the record the
// archive existed, and a second delete is a not-found like any deleted resource.
func TestDeleteBackupIsSoft(t *testing.T) {
	r, _, clk := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, "blog")
	if err := r.InsertBackup(ctx, sampleBackup("b1", "blog")); err != nil {
		t.Fatalf("insert: %v", err)
	}
	clk.Advance(5 * time.Minute)

	if err := r.DeleteBackup(ctx, "b1"); err != nil {
		t.Fatalf("delete backup: %v", err)
	}
	got, err := r.GetBackup(ctx, "b1")
	if err != nil {
		t.Fatalf("get deleted backup: %v", err)
	}
	if got.State != siterepo.BackupDeleted {
		t.Errorf("state = %q, want deleted", got.State)
	}
	if got.DeletedAt == nil || !got.DeletedAt.Equal(clk.Now()) {
		t.Errorf("deleted_at = %v, want %v", got.DeletedAt, clk.Now())
	}
	wantErr(t, r.DeleteBackup(ctx, "b1"), siterepo.ErrNotFound)
	wantErr(t, r.DeleteBackup(ctx, "missing"), siterepo.ErrNotFound)
}
