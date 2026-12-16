package agentcore

// Ledger settlement tests for the appstore lifecycle jobs: the job executor is
// the only writer of sp_appstore_installed in the agent, so these pin the
// install/start/stop/reload/uninstall transitions and the failure paths.

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"testing"

	"saopanel/internal/core/appstorerepo"
)

func appstoreSettlementFixture(t *testing.T) (*appsFixture, *appstorerepo.Repo, *Agent) {
	t.Helper()
	fx := newAppsFixture(t)
	manifestDir := writeCatalogManifests(t, map[string]string{
		"alpha.yaml": catalogSystemdManifest,
		"pma.yaml":   catalogFilesManifest,
	})
	fx.s.agent.appPaths = appPaths{
		ManifestDir: manifestDir,
		AppsRoot:    filepath.Join(t.TempDir(), "apps"),
		UnitDir:     filepath.Join(t.TempDir(), "units"),
	}
	fx.s.agent.opts.DB = fx.s.db
	// alpha's manifest requires web-server; satisfy it so the settlement
	// tests exercise the install path rather than the dependency gate.
	if _, err := fx.repo.Put(context.Background(), appstorerepo.Record{
		ID: "web", Version: "1.0.0", Build: "sao-r1",
		State: appstorerepo.Running, Capabilities: []string{"web-server"},
	}); err != nil {
		t.Fatalf("seed web-server provider: %v", err)
	}
	return fx, fx.repo, fx.s.agent
}

func TestAPIAppInstallQueuesInstallingRowAndSettlesRunning(t *testing.T) {
	fx, repo, a := appstoreSettlementFixture(t)
	rec := fx.do(t, http.MethodPost, apiPathApps+"/alpha/"+appActionInstall, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("install status = %d, want 202 (%s)", rec.Code, rec.Body)
	}
	row, err := repo.Get(context.Background(), "alpha")
	if err != nil {
		t.Fatalf("get installing row: %v", err)
	}
	if row.State != appstorerepo.Installing || row.Version != "1.2.3" || row.Build != "sao-r1" {
		t.Fatalf("queued row = %+v, want installing 1.2.3/sao-r1", row)
	}
	firstRV := row.ResourceVersion

	settleAppstoreJob(context.Background(), a, repo, appActionInstall, "alpha",
		okResult{ok: true})
	row, err = repo.Get(context.Background(), "alpha")
	if err != nil {
		t.Fatalf("get running row: %v", err)
	}
	if row.State != appstorerepo.Running || row.Unit != "saopanel-alpha" {
		t.Fatalf("settled row = %+v, want running/saopanel-alpha", row)
	}
	if row.ResourceVersion <= firstRV {
		t.Fatalf("resource_version = %d after success, want > %d", row.ResourceVersion, firstRV)
	}
}

func TestAppstoreSettlementLifecycleStates(t *testing.T) {
	_, repo, a := appstoreSettlementFixture(t)
	ctx := context.Background()
	if _, err := repo.Put(ctx, appstorerepo.Record{
		ID: "alpha", Version: "1.2.3", Build: "sao-r1", State: appstorerepo.Running,
	}); err != nil {
		t.Fatalf("seed row: %v", err)
	}
	row, _ := repo.Get(ctx, "alpha")
	rv := row.ResourceVersion

	settleAppstoreJob(ctx, a, repo, appActionStop, "alpha", okResult{ok: true})
	row, _ = repo.Get(ctx, "alpha")
	if row.State != appstorerepo.Stopped || row.ResourceVersion != rv+1 {
		t.Fatalf("after stop = %+v, want stopped rv %d", row, rv+1)
	}
	rv = row.ResourceVersion
	settleAppstoreJob(ctx, a, repo, appActionStart, "alpha", okResult{ok: true})
	row, _ = repo.Get(ctx, "alpha")
	if row.State != appstorerepo.Running || row.ResourceVersion != rv+1 {
		t.Fatalf("after start = %+v, want running rv %d", row, rv+1)
	}
	rv = row.ResourceVersion
	settleAppstoreJob(ctx, a, repo, appActionReload, "alpha", okResult{ok: true})
	row, _ = repo.Get(ctx, "alpha")
	if row.ResourceVersion != rv+1 || row.State != appstorerepo.Running {
		t.Fatalf("after reload = %+v, want running rv %d", row, rv+1)
	}
	settleAppstoreJob(ctx, a, repo, appActionUninstall, "alpha", okResult{ok: true})
	if _, err := repo.Get(ctx, "alpha"); !errors.Is(err, appstorerepo.ErrNotFound) {
		t.Fatalf("after uninstall get = %v, want ErrNotFound", err)
	}
}

func TestAppstoreSettlementFailureRestoresVisibleState(t *testing.T) {
	_, repo, a := appstoreSettlementFixture(t)
	ctx := context.Background()

	// A failed fresh install removes the provisional installing row.
	if _, err := repo.Put(ctx, appstorerepo.Record{ID: "alpha", State: appstorerepo.Installing}); err != nil {
		t.Fatalf("seed installing row: %v", err)
	}
	settleAppstoreJob(ctx, a, repo, appActionInstall, "alpha",
		okResult{ok: false, message: "download failed"})
	if _, err := repo.Get(ctx, "alpha"); !errors.Is(err, appstorerepo.ErrNotFound) {
		t.Fatalf("failed install row = %v, want ErrNotFound", err)
	}

	// A failed upgrade leaves the previous version running with the reason.
	if _, err := repo.Put(ctx, appstorerepo.Record{
		ID: "alpha", Version: "1.2.3", Build: "sao-r1", State: appstorerepo.Installing,
	}); err != nil {
		t.Fatalf("seed upgrading row: %v", err)
	}
	settleAppstoreJob(ctx, a, repo, appActionUpgrade, "alpha",
		okResult{ok: false, message: "probe failed"})
	row, _ := repo.Get(ctx, "alpha")
	if row.State != appstorerepo.Running || row.Message != "probe failed" {
		t.Fatalf("failed upgrade row = %+v, want running with message", row)
	}

	// A failed stop/start/reload only records the message, not a new state.
	settleAppstoreJob(ctx, a, repo, appActionStop, "alpha",
		okResult{ok: false, message: "stop failed"})
	row, _ = repo.Get(ctx, "alpha")
	if row.State != appstorerepo.Running || row.Message != "stop failed" {
		t.Fatalf("failed stop row = %+v, want running with message", row)
	}
}
