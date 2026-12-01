package appinstall

// The job-side entry point: one install, run inside the child process.
//
// It lives here rather than in the module because the child is the only place
// that may write files and talk to systemd (lint rules 12/13), and because a
// cancelled install has to die with its process.

import (
	"context"
	"io"
	"log/slog"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/appstore/state"
)

// JobRequest is what the child needs, all of it from the composition root.
type JobRequest struct {
	AppID        string
	Kind         string
	AppsRoot     string
	UnitDir      string
	ManifestDir  string
	DBPath       string
	DockerSocket string
}

// RunForJob installs one app and leaves the state row telling the truth.
//
// A cancelled install cannot write its own epitaph: the parent calls
// Installer.Cleanup after the child is gone and sets state back to
// not_installed. So this function only ever writes installing → running, or
// installing → stopped with the reason.
func RunForJob(ctx context.Context, req JobRequest, rep func(pct int, msg string), logw io.Writer) error {
	app, err := findManifest(req.ManifestDir, req.AppID)
	if err != nil {
		return err
	}
	inst, err := New(Options{
		AppsRoot: req.AppsRoot, UnitDir: req.UnitDir, Env: NewHost(),
		DockerSocket: req.DockerSocket,
		Logger:       slog.New(slog.NewTextHandler(logw, nil)),
	})
	if err != nil {
		return err
	}
	store, closeStore, err := state.OpenForJob(ctx, req.DBPath)
	if err != nil {
		return err
	}
	defer closeStore()

	rec := state.Record{ID: app.ID, Version: app.Version, Build: app.Build,
		VersionDir: app.Dir(), State: state.Installing, Unit: unitOfManifest(app),
		Capabilities: app.Capabilities}
	if err := store.Put(ctx, rec); err != nil {
		return err
	}
	// Reload keeps the process: only the configuration it reads changes, so it
	// does not go through the switch that installs or (re)starts.
	if req.Kind == "app_reload" {
		if err := inst.Reload(ctx, app); err != nil {
			rec.State, rec.Message = state.Stopped, err.Error()
			_ = store.Put(ctx, rec)
			return err
		}
		rec.State, rec.Message = state.Running, ""
		return store.Put(ctx, rec)
	}
	step := func(pct int, msg string) { rep(pct, msg) }
	err = runOne(ctx, inst, app, req.Kind, step)
	if err != nil {
		rec.State, rec.Message = state.Stopped, err.Error()
		if running, runErr := inst.Running(ctx, app); runErr == nil && running {
			rec.State = state.Running
		}
		_ = store.Put(ctx, rec)
		return err
	}
	if req.Kind == "app_uninstall" {
		return store.Delete(ctx, app.ID)
	}
	rec.State, rec.Message = state.Running, ""
	if req.Kind == "app_stop" {
		rec.State = state.Stopped
	}
	return store.Put(ctx, rec)
}

func runOne(ctx context.Context, inst *Installer, app manifest.Manifest, kind string, step Progress) error {
	switch kind {
	case "app_uninstall":
		return inst.Uninstall(ctx, app, step)
	case "app_start":
		return inst.Start(ctx, app)
	case "app_stop":
		return inst.Stop(ctx, app)
	default:
		return inst.Install(ctx, app, step)
	}
}

// findManifest loads one manifest out of the package directory.
func findManifest(dir, id string) (manifest.Manifest, error) {
	list, err := manifest.LoadDir(dir)
	if err != nil {
		return manifest.Manifest{}, err
	}
	for _, m := range list {
		if m.ID == id {
			return m, nil
		}
	}
	return manifest.Manifest{}, coded(CodeNotInstalled, "no manifest for "+id, nil)
}

// unitOfManifest mirrors the module's rule: the unit is the manifest's, and only
// the manifest may name it.
func unitOfManifest(m manifest.Manifest) string {
	if m.IsDocker() && m.Docker != nil {
		return m.Docker.EffectiveContainerName(m.ID)
	}
	if len(m.Services) > 0 {
		return m.Services[0].Unit
	}
	return "saopanel-" + m.ID
}

// openState is the guard: a child without a database cannot record anything, and
// an install that cannot be recorded must not run.
func openState(ctx context.Context, dbPath string) (*state.Store, func(), error) {
	if dbPath == "" {
		return nil, func() {}, coded(CodeNotInstalled, "no database path", nil)
	}
	return state.OpenForJob(ctx, dbPath)
}
