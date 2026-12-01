package appstore

// Files-app reload.
//
// phpMyAdmin is bytes for nginx and php-fpm to serve: installing it writes a
// vhost, uninstalling it removes one. Neither job restarts the web server, so
// without this the vhost only takes effect at the next unrelated reload.
//
// The trigger is a successful install/uninstall job, observed by the same lazy
// List() reconciliation that settles the app's state row. The job id is the
// deduplication key: List() polls every few seconds and would otherwise reload
// nginx on every poll. The map is process-local, as the job queue has no field
// for "this side effect already ran"; after a panel restart the newest job is
// replayed once.

import (
	"context"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/appstore/state"
	"saopanel/internal/jobs"
)

const webServerCapability = "web-server"

// reloadFilesWebServers asks every running web-server app to re-read its
// configuration after one files app changed the vhost set. It never returns an
// error: the files install/uninstall already succeeded, and a failed reload is
// a warning for the operator, not a reason to lie about that job.
func (m *Module) reloadFilesWebServers(ctx context.Context, job jobs.Job) {
	if !m.claimReload(job.ID) {
		return
	}
	if m.deps.Installer == nil {
		m.deps.Logger.Warn("app.files.reload", "app", job.Target, "job", job.ID,
			"err", "no installer")
		return
	}
	servers, err := m.runningWebServers(ctx)
	if err != nil {
		m.deps.Logger.Warn("app.files.reload.list", "app", job.Target, "job", job.ID, "err", err)
		return
	}
	if len(servers) == 0 {
		m.deps.Logger.Warn("app.files.reload", "app", job.Target, "job", job.ID,
			"reason", "no running web-server")
		return
	}
	for _, srv := range servers {
		if err := m.deps.Installer.Reload(ctx, srv); err != nil {
			m.deps.Logger.Warn("app.files.reload", "app", job.Target, "job", job.ID,
				"web", srv.ID, "err", err)
			continue
		}
		m.deps.Logger.Info("app.files.reload", "app", job.Target, "job", job.ID, "web", srv.ID)
	}
}

// claimReload marks an app job as handled. A missing id cannot be deduplicated,
// so it is refused rather than allowed to reload on every poll.
func (m *Module) claimReload(jobID string) bool {
	if jobID == "" {
		return false
	}
	m.reloadMu.Lock()
	defer m.reloadMu.Unlock()
	if m.reloadedJobs == nil {
		m.reloadedJobs = map[string]struct{}{}
	}
	if _, done := m.reloadedJobs[jobID]; done {
		return false
	}
	m.reloadedJobs[jobID] = struct{}{}
	return true
}

// runningWebServers returns the installed, running apps that provide the
// web-server capability. A files app is never a server even if a manifest
// declares the capability: there is no unit to reload.
func (m *Module) runningWebServers(ctx context.Context) ([]manifest.Manifest, error) {
	records, err := m.deps.State.List(ctx)
	if err != nil {
		return nil, err
	}
	manifests, err := m.Manifests()
	if err != nil {
		return nil, err
	}
	byID := make(map[string]manifest.Manifest, len(manifests))
	for _, mf := range manifests {
		byID[mf.ID] = mf
	}
	out := make([]manifest.Manifest, 0, 1)
	for _, rec := range records {
		if rec.State != state.Running || !hasCapability(rec.Capabilities, webServerCapability) {
			continue
		}
		mf, ok := byID[rec.ID]
		if !ok {
			m.deps.Logger.Warn("app.files.reload.manifest-missing", "app", rec.ID)
			continue
		}
		if mf.IsFiles() {
			continue
		}
		out = append(out, mf)
	}
	return out, nil
}

func hasCapability(list []string, want string) bool {
	for _, name := range list {
		if name == want {
			return true
		}
	}
	return false
}
