package agentcore

// The end-to-end assertion for the production bug: an installed app whose
// directory exists but whose ledger row does not must appear in GET /v1/apps
// after the startup pass. The reconcile rules are tested in
// internal/appstore/reconcile; this test pins the wiring the agent startup uses
// (agent app paths -> repository -> API reader) and needs no systemd.

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"saopanel/pkg/agentapi"
)

type fakeUnitActive struct{ active bool }

func (f fakeUnitActive) UnitActive(context.Context, string) (bool, error) {
	return f.active, nil
}

func TestReconciledAppAppearsInAPIList(t *testing.T) {
	fx := newAppsFixture(t)
	root := t.TempDir()
	manifestDir := filepath.Join(root, "share", "manifests")
	appsRoot := filepath.Join(root, "apps")
	for _, dir := range []string{manifestDir, appsRoot} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	if err := os.WriteFile(filepath.Join(manifestDir, "alpha.yaml"),
		[]byte(catalogSystemdManifest), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	versionDir := filepath.Join(appsRoot, "alpha", "1.2.3-sao-r1")
	if err := os.MkdirAll(versionDir, 0o755); err != nil {
		t.Fatalf("mkdir version dir: %v", err)
	}
	if err := os.Symlink(versionDir, filepath.Join(appsRoot, "alpha", "current")); err != nil {
		t.Fatalf("symlink current: %v", err)
	}
	fx.s.agent.appPaths = appPaths{ManifestDir: manifestDir, AppsRoot: appsRoot}

	res, err := fx.s.agent.ReconcileInstalledApps(context.Background(), fx.repo,
		fakeUnitActive{active: true}, discardLogger())
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if res.Added != 1 {
		t.Fatalf("result = %+v, want one added row", res)
	}

	rec := fx.do(t, http.MethodGet, "/v1/apps", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/apps = %d: %s", rec.Code, rec.Body.String())
	}
	list := dataAs[agentapi.AppList](t, envelopeOf(t, rec))
	if len(list.Items) != 1 {
		t.Fatalf("items = %+v, want the reconciled app", list.Items)
	}
	app := list.Items[0]
	if app.ID != "alpha" || app.State != "running" || app.AppVersion != "1.2.3" ||
		app.Build != "sao-r1" || app.Unit != "saopanel-alpha" {
		t.Errorf("app = %+v, want the reconciled alpha row", app)
	}
}
