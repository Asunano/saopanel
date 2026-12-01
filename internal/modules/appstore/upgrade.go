package appstore

import (
	"context"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/appstore/state"
	"saopanel/internal/jobs"
	"saopanel/internal/jobs/appinstall"
)

func (m *Module) upgrade(ctx context.Context, id string) (jobs.Job, error) {
	mf, ok, err := m.find(id)
	if err != nil {
		return jobs.Job{}, err
	}
	if !ok {
		return jobs.Job{}, appinstall.Coded("app_not_found", "no manifest for "+id, nil)
	}
	if m.deps.Jobs == nil {
		return jobs.Job{}, appinstall.Coded("executor_unavailable", "this panel has no job queue", nil)
	}
	if m.deps.State == nil {
		return jobs.Job{}, appinstall.Coded("not_installed", "appstore state is not wired", nil)
	}
	rec, found, err := m.deps.State.Get(ctx, id)
	if err != nil {
		return jobs.Job{}, err
	}
	if !found || rec.State == state.NotInstalled {
		return jobs.Job{}, appinstall.Coded("not_installed", id+" is not installed", nil)
	}
	if rec.State == state.Installing || rec.State == state.Removing {
		return jobs.Job{}, appinstall.Coded(appinstall.CodeBusy,
			"another operation on "+id+" is in progress", nil)
	}
	if rec.Version == mf.Version && rec.Build == mf.Build {
		return jobs.Job{}, appinstall.Coded("app_up_to_date",
			id+" is already at "+mf.Version+"-"+mf.Build, nil)
	}
	if err := m.checkRequires(ctx, mf); err != nil {
		return jobs.Job{}, err
	}
	job, created, err := m.deps.Jobs.Submit(ctx, m.jobSpec(mf))
	if err != nil {
		return jobs.Job{}, err
	}
	if created {
		if err := m.deps.State.SetState(ctx, id, state.Installing, ""); err != nil {
			return job, err
		}
	}
	m.deps.Logger.Info("app.upgrade.submit", "app", id, "job", job.ID,
		"from", rec.Version+"-"+rec.Build, "to", mf.Version+"-"+mf.Build)
	return job, nil
}

// recordInstalledVersion keeps the state row's identity in sync after an
// install job succeeds. Upgrades submit the job while the old row still names
// the running version; the child updates it too, but the panel is the final
// arbiter of the card it renders.
func (m *Module) recordInstalledVersion(ctx context.Context, mf manifest.Manifest, alive bool) {
	if m.deps.State == nil {
		return
	}
	st, msg := state.Running, ""
	if !alive {
		st, msg = state.Stopped, "process is not running after install"
		if rec, ok, err := m.deps.State.Get(ctx, mf.ID); err == nil && ok {
			st, msg = rec.State, rec.Message
		}
	}
	_ = m.deps.State.Put(ctx, state.Record{
		ID: mf.ID, Version: mf.Version, Build: mf.Build, VersionDir: mf.Dir(),
		State: st, Unit: unitOf(mf), Capabilities: mf.Capabilities, Message: msg,
	})
}
