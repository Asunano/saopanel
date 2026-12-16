package agentcore

// The installed-app ledger settlement for the appstore lifecycle jobs.
//
// P4b-4 moved the six lifecycle actions onto node jobs, but only the job
// executor (and not the old panel module) knows whether the run succeeded.
// This file is that writer: it records installing/removing when an action is
// queued or claimed, writes the final running/stopped row (or deletes it) when
// the scope child finishes, and leaves the failure message on a row that is
// still installed. Without it a successful install never appears in
// GET /v1/apps, start/stop can never change state and an uninstall leaves a
// row that blocks the next install with app_exists.
//
// The repository owns resource_version and updated_at, so every write here is
// a Put/SetState/Bump/Delete on the row rather than a hand-built UPDATE.

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/core/appstorerepo"
	"saopanel/internal/core/store"
)

// appstoreLedger builds the ledger repository from the node database the
// executor was registered with. Nil keeps the executor usable in tests and on
// a node without a database: the job still runs, only the row is not written.
func appstoreLedgerFromDB(a *Agent, db *store.DB) *appstorerepo.Repo {
	if a == nil || db == nil || db.SQL() == nil {
		return nil
	}
	return appstorerepo.New(db.SQL(), a.NodeID(), time.Now)
}

// appstoreLedger is the fallback for callers that only have the agent.
func appstoreLedger(a *Agent) *appstorerepo.Repo {
	if a == nil {
		return nil
	}
	return appstoreLedgerFromDB(a, a.opts.DB)
}

// appstoreManifest loads one manifest by id from the agent's packaged
// directory. A missing directory or broken manifest is reported as not found:
// the action will fail in the child with the installer's own error.
func appstoreManifest(a *Agent, id string) (manifest.Manifest, bool) {
	if a == nil || strings.TrimSpace(a.appPaths.ManifestDir) == "" {
		return manifest.Manifest{}, false
	}
	list, err := loadCatalogManifests(a.appPaths.ManifestDir, appstoreLogger(a))
	if err != nil {
		return manifest.Manifest{}, false
	}
	for _, m := range list {
		if m.ID == id {
			return m, true
		}
	}
	return manifest.Manifest{}, false
}

func appstoreLogger(a *Agent) *slog.Logger {
	if a != nil && a.log != nil {
		return a.log
	}
	return slog.Default()
}

// appstoreUnit is the ledger's unit column: the first systemd unit for a
// service app, the managed container name for a docker app, and empty for a
// files app (which starts no process of its own).
func appstoreUnit(m manifest.Manifest) string {
	if m.IsFiles() {
		return ""
	}
	if m.IsDocker() {
		if m.Docker == nil {
			return ""
		}
		return m.Docker.EffectiveContainerName(m.ID)
	}
	for _, s := range m.Services {
		if u := strings.TrimSpace(s.Unit); u != "" {
			return u
		}
	}
	return "saopanel-" + m.ID
}

// appstoreRecord maps a manifest and lifecycle state to one ledger row.
func appstoreRecord(a *Agent, m manifest.Manifest, state appstorerepo.State,
	message string) appstorerepo.Record {
	appsRoot := ""
	if a != nil {
		appsRoot = a.appPaths.AppsRoot
	}
	return appstorerepo.Record{
		ID:           m.ID,
		Version:      m.Version,
		Build:        m.Build,
		VersionDir:   filepath.Join(appsRoot, m.ID, m.Dir()),
		State:        state,
		Unit:         appstoreUnit(m),
		Capabilities: append([]string(nil), m.Capabilities...),
		Message:      message,
	}
}

// appstoreInstalledState is the row state after a successful install or
// upgrade: the app is installed and its files/unit/container are in place.
// A files app has no independent process, but it is ready to be served, which
// is what the state column means for it (same as a running service).
func appstoreInstalledState(manifest.Manifest) appstorerepo.State {
	return appstorerepo.Running
}

// markAppstoreAction records the in-flight state before the job can be
// observed. It is called by the write handler right after queueing (so the
// store page starts polling the installing/removing row) and again when the
// executor claims the row (so a job inserted by another writer still settles).
func markAppstoreAction(ctx context.Context, a *Agent, repo *appstorerepo.Repo,
	action, id string) error {
	if repo == nil {
		return nil
	}
	switch action {
	case appActionInstall:
		if m, ok := appstoreManifest(a, id); ok {
			_, err := repo.Put(ctx, appstoreRecord(a, m, appstorerepo.Installing, "install queued"))
			return err
		}
		_, err := repo.Put(ctx, appstorerepo.Record{ID: id, State: appstorerepo.Installing,
			Message: "install queued"})
		return err
	case appActionUpgrade:
		_, err := repo.SetState(ctx, id, appstorerepo.Installing, "upgrade queued")
		if errors.Is(err, appstorerepo.ErrNotFound) {
			if m, ok := appstoreManifest(a, id); ok {
				_, err = repo.Put(ctx, appstoreRecord(a, m, appstorerepo.Installing, "upgrade queued"))
			}
		}
		return err
	case appActionUninstall:
		_, err := repo.SetState(ctx, id, appstorerepo.Removing, "uninstall queued")
		if errors.Is(err, appstorerepo.ErrNotFound) {
			return nil
		}
		return err
	}
	return nil
}

// settleAppstoreJob writes the terminal ledger state after the scope child
// returns. A failed fresh install deletes the provisional row, a failed
// upgrade/start/stop/reload keeps the installed row with the failure message,
// and a successful uninstall deletes the row.
func settleAppstoreJob(ctx context.Context, a *Agent, repo *appstorerepo.Repo,
	action, id string, res okResult) {
	if repo == nil || a == nil {
		return
	}
	log := appstoreLogger(a)
	if res.ok {
		settleAppstoreSuccess(ctx, a, repo, action, id, log)
		return
	}
	settleAppstoreFailure(ctx, a, repo, action, id, res.message, log)
}

// okResult is the tiny pair the executor has after runScopedJob; it keeps the
// settler independent of protocol.Frame details.
type okResult struct {
	ok      bool
	message string
}

func settleAppstoreSuccess(ctx context.Context, a *Agent, repo *appstorerepo.Repo,
	action, id string, log *slog.Logger) {
	switch action {
	case appActionInstall, appActionUpgrade:
		m, ok := appstoreManifest(a, id)
		if !ok {
			log.Warn("appstore: installed manifest not found while settling ledger",
				"app", id, "action", action)
			setAppstoreState(ctx, repo, id, appstorerepo.Running, "", true, log)
			return
		}
		rec := appstoreRecord(a, m, appstoreInstalledState(m), "")
		rec.Bump = true
		if _, err := repo.Put(ctx, rec); err != nil {
			log.Error("appstore: settle installed row", "app", id, "action", action, "err", err)
		}
	case appActionStart:
		setAppstoreState(ctx, repo, id, appstorerepo.Running, "", true, log)
	case appActionStop:
		setAppstoreState(ctx, repo, id, appstorerepo.Stopped, "", true, log)
	case appActionReload:
		if _, err := repo.Bump(ctx, id); err != nil && !errors.Is(err, appstorerepo.ErrNotFound) {
			log.Error("appstore: bump reloaded row", "app", id, "err", err)
		}
	case appActionUninstall:
		if err := repo.Delete(ctx, id); err != nil && !errors.Is(err, appstorerepo.ErrNotFound) {
			log.Error("appstore: delete uninstalled row", "app", id, "err", err)
		}
	}
}

func settleAppstoreFailure(ctx context.Context, a *Agent, repo *appstorerepo.Repo,
	action, id, message string, log *slog.Logger) {
	if message == "" {
		message = action + " failed"
	}
	switch action {
	case appActionInstall:
		if err := repo.Delete(ctx, id); err != nil && !errors.Is(err, appstorerepo.ErrNotFound) {
			log.Error("appstore: remove failed install row", "app", id, "err", err)
		}
	case appActionUpgrade:
		// The installer rolls the previous version back and starts it; a
		// failed upgrade therefore leaves a working app, not an installing one.
		setAppstoreState(ctx, repo, id, appstorerepo.Running, message, false, log)
	case appActionUninstall:
		setAppstoreState(ctx, repo, id, appstorerepo.Stopped, message, false, log)
	case appActionStart, appActionStop, appActionReload:
		rec, err := repo.Get(ctx, id)
		if err != nil {
			if !errors.Is(err, appstorerepo.ErrNotFound) {
				log.Error("appstore: read row for failed action", "app", id, "err", err)
			}
			return
		}
		setAppstoreState(ctx, repo, id, rec.State, message, false, log)
	}
}

// setAppstoreState moves an existing row's state/message, optionally bumping
// resource_version for a successful lifecycle change.
func setAppstoreState(ctx context.Context, repo *appstorerepo.Repo, id string,
	state appstorerepo.State, message string, bump bool, log *slog.Logger) {
	rec, err := repo.Get(ctx, id)
	if err != nil {
		if !errors.Is(err, appstorerepo.ErrNotFound) {
			log.Error("appstore: read row for state change", "app", id, "err", err)
		}
		return
	}
	rec.State = state
	rec.Message = message
	rec.Bump = bump
	if _, err := repo.Put(ctx, rec); err != nil {
		log.Error("appstore: write row state", "app", id, "state", string(state), "err", err)
	}
}
