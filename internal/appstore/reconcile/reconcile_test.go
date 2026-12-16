package reconcile_test

// The reconcile pass is tested against a real node database and real manifest
// files. The unit runner is the only fake: that is the whole point of the
// interface, because a test machine has no systemd and must not need it.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/appstore/reconcile"
	"saopanel/internal/core/appstorerepo"
	"saopanel/internal/core/store"
)

// fakeUnits is the systemd seam. It records the units it was asked about so a
// test can assert the pass asked the manifest's first service, not an id guess.
type fakeUnits struct {
	active bool
	err    error
	calls  []string
}

func (f *fakeUnits) UnitActive(_ context.Context, unit string) (bool, error) {
	f.calls = append(f.calls, unit)
	return f.active, f.err
}

// countingLedger wraps the real repository so a test can prove "untouched"
// means no write rather than "the fields happened to be equal".
type countingLedger struct {
	repo *appstorerepo.Repo
	puts int
}

func (l *countingLedger) List(ctx context.Context) ([]appstorerepo.Record, error) {
	return l.repo.List(ctx)
}

func (l *countingLedger) Put(ctx context.Context, rec appstorerepo.Record) (appstorerepo.Record, error) {
	l.puts++
	return l.repo.Put(ctx, rec)
}

type fixture struct {
	root        string
	manifestDir string
	appsRoot    string
	repo        *appstorerepo.Repo
	ledger      *countingLedger
	units       *fakeUnits
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	manifestDir := filepath.Join(root, "share", "manifests")
	appsRoot := filepath.Join(root, "apps")
	for _, dir := range []string{manifestDir, appsRoot} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	db, err := store.OpenNode(context.Background(), filepath.Join(root, "state", "node.db"))
	if err != nil {
		t.Fatalf("open node db: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close node db: %v", err)
		}
	})
	repo := appstorerepo.New(db.SQL(), "n_test", time.Now)
	return &fixture{
		root: root, manifestDir: manifestDir, appsRoot: appsRoot,
		repo: repo, ledger: &countingLedger{repo: repo}, units: &fakeUnits{},
	}
}

// addManifest writes one service app manifest. The body is valid for
// manifest.Load, so the pass reads the same file shape the release ships.
func (f *fixture) addManifest(t *testing.T, id string) {
	t.Helper()
	body := serviceManifest(id)
	path := filepath.Join(f.manifestDir, id+".yaml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write manifest %s: %v", id, err)
	}
}

func serviceManifest(id string) string {
	return fmt.Sprintf(`id: %s
name: %s
version: 1.2.3
build: sao-r1
runtime:
  kind: systemd
  executable: bin/%s
install:
  type: tarball
  url: https://dl.example.test/%s-1.2.3-sao-r1-linux-amd64.tar.gz
  sha256: "%s"
  size: 1
capabilities: [service, config]
services:
  - unit: saopanel-%s
    ports: [8080]
uninstall:
  remove: ["{prefix}"]
`, id, id, id, id, strings.Repeat("a", 64), id)
}

// install creates the version tree and points current at it. The manifest's
// version/build are the same, which is the production nginx shape.
func (f *fixture) install(t *testing.T, id string) string {
	t.Helper()
	dir := filepath.Join(f.appsRoot, id, "1.2.3-sao-r1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir version dir: %v", err)
	}
	if err := os.Symlink(dir, filepath.Join(f.appsRoot, id, "current")); err != nil {
		t.Fatalf("symlink current: %v", err)
	}
	return dir
}

// dangling leaves a current symlink pointing at a tree that is not there: the
// installer calls this current_dangling and refuses to treat it as installed.
func (f *fixture) dangling(t *testing.T, id string) {
	t.Helper()
	link := filepath.Join(f.appsRoot, id, "current")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatalf("mkdir app dir: %v", err)
	}
	if err := os.Symlink(filepath.Join(f.appsRoot, id, "9.9.9-sao-r9"), link); err != nil {
		t.Fatalf("dangling symlink: %v", err)
	}
}

func (f *fixture) run(t *testing.T) (reconcile.Result, error) {
	t.Helper()
	return reconcile.Run(context.Background(), reconcile.Options{
		ManifestDir: f.manifestDir,
		AppsRoot:    f.appsRoot,
		Ledger:      f.ledger,
		Units:       f.units,
	})
}

func resolved(t *testing.T, path string) string {
	t.Helper()
	got, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("resolve %s: %v", path, err)
	}
	return got
}

// TestRunAddsRowForRunningApp is the production bug: nginx is installed under
// apps/nginx/current and the unit is active, but there is no ledger row.
func TestRunAddsRowForRunningApp(t *testing.T) {
	f := newFixture(t)
	f.addManifest(t, "alpha")
	versionDir := f.install(t, "alpha")
	f.units.active = true

	res, err := f.run(t)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if res.Scanned != 1 || res.Added != 1 || res.Healed != 0 || res.Failed != 0 {
		t.Fatalf("result = %+v, want one added row", res)
	}
	rec, err := f.repo.Get(context.Background(), "alpha")
	if err != nil {
		t.Fatalf("get reconciled row: %v", err)
	}
	if rec.Version != "1.2.3" || rec.Build != "sao-r1" {
		t.Errorf("version/build = %s/%s, want 1.2.3/sao-r1", rec.Version, rec.Build)
	}
	if want := resolved(t, versionDir); rec.VersionDir != want {
		t.Errorf("version_dir = %q, want %q", rec.VersionDir, want)
	}
	if rec.State != appstorerepo.Running {
		t.Errorf("state = %q, want running", rec.State)
	}
	if rec.Unit != "saopanel-alpha" {
		t.Errorf("unit = %q, want saopanel-alpha", rec.Unit)
	}
	if strings.Join(rec.Capabilities, ",") != "service,config" {
		t.Errorf("capabilities = %v, want [service config]", rec.Capabilities)
	}
	if rec.Message != reconcile.DefaultMessage {
		t.Errorf("message = %q, want %q", rec.Message, reconcile.DefaultMessage)
	}
	if rec.ResourceVersion != 1 {
		t.Errorf("resource_version = %d, want 1", rec.ResourceVersion)
	}
	if len(f.units.calls) != 1 || f.units.calls[0] != "saopanel-alpha" {
		t.Errorf("unit calls = %v, want [saopanel-alpha]", f.units.calls)
	}
}

// TestRunAddsStoppedRowForInactiveUnit: the directory is enough to say the app
// is installed; the unit decides only whether it is running.
func TestRunAddsStoppedRowForInactiveUnit(t *testing.T) {
	f := newFixture(t)
	f.addManifest(t, "alpha")
	f.install(t, "alpha")
	f.units.active = false

	res, err := f.run(t)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if res.Added != 1 {
		t.Fatalf("result = %+v, want one added row", res)
	}
	rec, err := f.repo.Get(context.Background(), "alpha")
	if err != nil {
		t.Fatalf("get reconciled row: %v", err)
	}
	if rec.State != appstorerepo.Stopped {
		t.Errorf("state = %q, want stopped", rec.State)
	}
}

// TestRunSkipsMissingAndBrokenCurrent: neither an absent current nor a symlink
// into a removed tree is an installed app, and neither may create a row.
func TestRunSkipsMissingAndBrokenCurrent(t *testing.T) {
	f := newFixture(t)
	f.addManifest(t, "alpha")
	f.addManifest(t, "beta")
	f.dangling(t, "beta")
	f.units.active = true

	res, err := f.run(t)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if res.Added != 0 || res.Healed != 0 {
		t.Fatalf("result = %+v, want no written rows", res)
	}
	rows, err := f.repo.List(context.Background())
	if err != nil {
		t.Fatalf("list rows: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("rows = %v, want none", rows)
	}
	if f.ledger.puts != 0 {
		t.Errorf("ledger writes = %d, want 0", f.ledger.puts)
	}
}

// TestRunLeavesExistingRowUntouched: an existing non-not_installed row is the
// authority. Even a unit answer that contradicts it must not rewrite it.
func TestRunLeavesExistingRowUntouched(t *testing.T) {
	f := newFixture(t)
	f.addManifest(t, "alpha")
	f.install(t, "alpha")
	f.units.active = false
	seed := appstorerepo.Record{
		ID: "alpha", Version: "1.0.0", Build: "sao-r0",
		VersionDir: "/somewhere/else", State: appstorerepo.Running,
		Unit: "saopanel-alpha", Capabilities: []string{"legacy"},
		Message: "written by the install job",
	}
	if _, err := f.repo.Put(context.Background(), seed); err != nil {
		t.Fatalf("seed row: %v", err)
	}

	res, err := f.run(t)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if res.Added != 0 || res.Healed != 0 || res.Untouched != 1 {
		t.Fatalf("result = %+v, want one untouched row", res)
	}
	if f.ledger.puts != 0 {
		t.Errorf("ledger writes = %d, want 0", f.ledger.puts)
	}
	rec, err := f.repo.Get(context.Background(), "alpha")
	if err != nil {
		t.Fatalf("get row: %v", err)
	}
	if rec.State != appstorerepo.Running || rec.Message != seed.Message ||
		rec.Version != seed.Version || rec.VersionDir != seed.VersionDir {
		t.Errorf("row was rewritten: %+v", rec)
	}
}
