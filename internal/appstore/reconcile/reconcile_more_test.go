package reconcile_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"saopanel/internal/appstore/reconcile"
	"saopanel/internal/core/appstorerepo"
)

// TestRunHealsNotInstalledRow: not_installed says "the files are gone"; when
// they are not, the files win. The application version is unchanged, so
// resource_version is not bumped: a boot read is not a new version for a client
// to observe.
func TestRunHealsNotInstalledRow(t *testing.T) {
	f := newFixture(t)
	f.addManifest(t, "alpha")
	f.install(t, "alpha")
	f.units.active = true
	if _, err := f.repo.Put(context.Background(), appstorerepo.Record{
		ID: "alpha", Version: "1.2.3", Build: "sao-r1",
		VersionDir: "/gone", State: appstorerepo.NotInstalled,
		Unit: "saopanel-alpha", Message: "files removed",
	}); err != nil {
		t.Fatalf("seed not_installed row: %v", err)
	}

	res, err := f.run(t)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if res.Healed != 1 || res.Added != 0 {
		t.Fatalf("result = %+v, want one healed row", res)
	}
	rec, err := f.repo.Get(context.Background(), "alpha")
	if err != nil {
		t.Fatalf("get healed row: %v", err)
	}
	if rec.State != appstorerepo.Running || rec.Message != reconcile.DefaultMessage {
		t.Errorf("healed row = %+v, want running with the reconcile message", rec)
	}
	if rec.ResourceVersion != 1 {
		t.Errorf("resource_version = %d, want 1 (a boot read must not invalidate ETags)", rec.ResourceVersion)
	}
}

// TestRunIsIdempotent: the second start sees the row the first one wrote and
// must not write it again.
func TestRunIsIdempotent(t *testing.T) {
	f := newFixture(t)
	f.addManifest(t, "alpha")
	f.install(t, "alpha")
	f.units.active = true

	first, err := f.run(t)
	if err != nil {
		t.Fatalf("first reconcile: %v", err)
	}
	if first.Added != 1 {
		t.Fatalf("first result = %+v, want one added row", first)
	}
	before, err := f.repo.Get(context.Background(), "alpha")
	if err != nil {
		t.Fatalf("get row: %v", err)
	}

	second, err := f.run(t)
	if err != nil {
		t.Fatalf("second reconcile: %v", err)
	}
	if second.Added != 0 || second.Healed != 0 || second.Untouched != 1 {
		t.Fatalf("second result = %+v, want one untouched row", second)
	}
	if f.ledger.puts != 1 {
		t.Errorf("ledger writes = %d, want 1 (only the first pass writes)", f.ledger.puts)
	}
	after, err := f.repo.Get(context.Background(), "alpha")
	if err != nil {
		t.Fatalf("get row after second pass: %v", err)
	}
	if after.ResourceVersion != before.ResourceVersion ||
		!after.UpdatedAt.Equal(before.UpdatedAt) || after.State != before.State ||
		after.Message != before.Message {
		t.Errorf("second pass changed the row: before=%+v after=%+v", before, after)
	}
}

// TestRunAcceptsCurrentDirectory: an existing install may have current as a
// real directory rather than a version symlink. It still is installed; the
// version then has to come from the manifest.
func TestRunAcceptsCurrentDirectory(t *testing.T) {
	f := newFixture(t)
	f.addManifest(t, "alpha")
	current := filepath.Join(f.appsRoot, "alpha", "current")
	if err := os.MkdirAll(current, 0o755); err != nil {
		t.Fatalf("mkdir current dir: %v", err)
	}
	f.units.active = true

	res, err := f.run(t)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if res.Added != 1 {
		t.Fatalf("result = %+v, want one added row", res)
	}
	rec, err := f.repo.Get(context.Background(), "alpha")
	if err != nil {
		t.Fatalf("get row: %v", err)
	}
	if want := resolved(t, current); rec.VersionDir != want {
		t.Errorf("version_dir = %q, want %q", rec.VersionDir, want)
	}
	if rec.Version != "1.2.3" || rec.Build != "sao-r1" {
		t.Errorf("version/build = %s/%s, want the manifest's 1.2.3/sao-r1", rec.Version, rec.Build)
	}
}

// TestRunReportsUnitRunnerFailureWithoutWriting: a unit the runner cannot
// answer for is skipped, not guessed as stopped.
func TestRunReportsUnitRunnerFailureWithoutWriting(t *testing.T) {
	f := newFixture(t)
	f.addManifest(t, "alpha")
	f.install(t, "alpha")
	f.units.err = errors.New("systemd unavailable")

	res, err := f.run(t)
	if err == nil {
		t.Fatal("a runner failure must be reported")
	}
	if res.Failed != 1 || res.Added != 0 {
		t.Fatalf("result = %+v, want one failure and no row", res)
	}
	if f.ledger.puts != 0 {
		t.Errorf("ledger writes = %d, want 0", f.ledger.puts)
	}
	if _, getErr := f.repo.Get(context.Background(), "alpha"); !errors.Is(getErr, appstorerepo.ErrNotFound) {
		t.Errorf("row exists after a runner failure: %v", getErr)
	}
}
