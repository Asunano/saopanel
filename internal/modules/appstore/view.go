package appstore

import (
	"context"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/appstore/state"
	"saopanel/internal/jobs"
)

// View is one card: the manifest plus what is installed and what is happening.
type View struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Build        string   `json:"build"`
	Summary      string   `json:"summary"`
	Capabilities []string `json:"capabilities"`
	// Kind and Requires are what the install dialog needs: a files app has no
	// start/stop, and the requirements say what has to exist first.
	Kind            string    `json:"kind"`
	Runtime         string    `json:"runtime"`
	Requires        []string  `json:"requires"`
	Ports           []int     `json:"ports"`
	Image           string    `json:"image,omitempty"`
	ContainerName   string    `json:"container_name,omitempty"`
	ContainerState  string    `json:"container_state,omitempty"`
	ContainerHealth string    `json:"container_health,omitempty"`
	ContainerError  string    `json:"container_error,omitempty"`
	State           string    `json:"state"`
	InstalledVer    string    `json:"installed_version,omitempty"`
	UpdateAvailable bool      `json:"update_available,omitempty"`
	Message         string    `json:"message,omitempty"`
	Progress        *progress `json:"progress,omitempty"`
}

// settleView folds one app's job into its card. reclaim moves the state row;
// the row is read back so the first poll after a successful install is running,
// not installing.
func (m *Module) settleView(ctx context.Context, v *View, mf manifest.Manifest, job jobs.Job) {
	m.reclaim(ctx, mf, job)
	if m.deps.State != nil {
		if rec, found, err := m.deps.State.Get(ctx, mf.ID); err == nil && found {
			v.State = string(rec.State)
			v.InstalledVer = rec.Version + "-" + rec.Build
			v.Message = rec.Message
			v.UpdateAvailable = updateAvailable(rec, mf)
		} else if err == nil {
			v.State, v.InstalledVer, v.Message, v.UpdateAvailable = string(state.NotInstalled), "", "", false
		}
	}
	if !job.Status.Terminal() {
		if v.State == string(state.Installing) || v.State == string(state.Removing) {
			v.Progress = progressOf(job)
		}
		return
	}
	v.Progress = nil
	if job.Status != jobs.StatusSucceeded {
		m.applyJobState(v, mf, job)
	}
}

// applyJobState renders a job that did not succeed into the card: the state comes
// from the filesystem, the message from the job.
func (m *Module) applyJobState(v *View, mf manifest.Manifest, job jobs.Job) {
	if mf.IsDocker() {
		// The state row and live container projection are more accurate than
		// guessing from a manifest that has no tree on disk.
		v.Message = job.Message
		return
	}
	if job.Kind == jobs.KindAppInstall || job.Kind == jobs.KindAppUninstall {
		st, installed := m.project(mf)
		v.State = string(st)
		if !installed {
			v.InstalledVer = ""
		}
	} else {
		v.State = string(state.Stopped)
	}
	v.Message = job.Message
}

func runtimeOf(m manifest.Manifest) string {
	switch {
	case m.IsDocker():
		return "docker"
	case m.IsFiles():
		return "files"
	default:
		return "systemd"
	}
}

func (m *Module) viewFor(ctx context.Context, mf manifest.Manifest, byID map[string]state.Record) View {
	v := View{ID: mf.ID, Name: mf.Name, Version: mf.Version, Build: mf.Build,
		Summary: mf.Summary, Capabilities: append([]string{}, mf.Capabilities...),
		Requires: append([]string{}, mf.Requires...),
		Ports:    append([]int{}, mf.Ports...), State: string(state.NotInstalled),
		Runtime: runtimeOf(mf)}
	if mf.IsFiles() {
		v.Kind = manifest.KindFiles
	}
	if mf.IsDocker() && mf.Docker != nil {
		v.Image = mf.Docker.Image
		v.ContainerName = mf.Docker.EffectiveContainerName(mf.ID)
		if published := mf.Docker.PublishedPorts(); len(published) > 0 {
			v.Ports = published
		}
	}
	if len(v.Ports) == 0 && len(mf.Services) > 0 {
		v.Ports = mf.Services[0].Ports
	}
	if rec, ok := byID[mf.ID]; ok {
		v.State = string(rec.State)
		v.InstalledVer = rec.Version + "-" + rec.Build
		v.Message = rec.Message
		v.UpdateAvailable = updateAvailable(rec, mf)
	}
	if job, ok := m.jobFor(ctx, mf.ID); ok {
		m.settleView(ctx, &v, mf, job)
	}
	if mf.IsDocker() && v.State != string(state.NotInstalled) {
		if status, statusErr, ok := m.liveContainer(ctx, mf); ok {
			v.ContainerState = status.State
			v.ContainerHealth = status.Health
			if statusErr != nil {
				v.ContainerError = statusErr.Error()
			}
			if len(status.Ports) > 0 {
				v.Ports = status.Ports
			}
		}
	}
	return v
}
