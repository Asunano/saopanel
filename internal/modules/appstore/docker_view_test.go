package appstore

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/appstore/state"
	"saopanel/internal/jobs"
)

type fakeContainerStatus struct {
	gotApp  string
	gotName string
	value   ContainerStatus
}

func (f *fakeContainerStatus) AppContainerStatus(_ context.Context, appID, name string) (ContainerStatus, error) {
	f.gotApp, f.gotName = appID, name
	return f.value, nil
}

func TestDockerAppCardShowsRuntimeAndLiveContainer(t *testing.T) {
	dir := t.TempDir()
	manifests := filepath.Join(dir, "manifests")
	if err := os.MkdirAll(manifests, 0o755); err != nil {
		t.Fatal(err)
	}
	yaml := `id: demo
name: Demo
version: 2.0.0
build: sao-r2
runtime: docker
docker:
  image: registry.example.com/demo:2.0.0
  container_name: saopanel-demo
  ports: ["18080:80"]
uninstall:
  keep: ["{data}"]
`
	if err := os.WriteFile(filepath.Join(manifests, "demo.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	st := newMemoryState()
	st.rec["demo"] = state.Record{
		ID: "demo", Version: "2.0.0", Build: "sao-r2", State: state.Running,
		Unit: "saopanel-demo",
	}
	live := &fakeContainerStatus{value: ContainerStatus{
		State: "running", Health: "healthy", Image: "registry.example.com/demo:2.0.0",
		Ports: []int{18080},
	}}
	m := New(Deps{
		State: st, ManifestDir: manifests, AppsRoot: filepath.Join(dir, "apps"),
		Installer: &bootRunner{running: map[string]bool{"demo": true}},
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	m.SetContainerStatus(live)
	apps, err := m.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 {
		t.Fatalf("apps = %+v", apps)
	}
	app := apps[0]
	if app.Runtime != "docker" || app.Image != "registry.example.com/demo:2.0.0" ||
		app.ContainerName != "saopanel-demo" || app.ContainerState != "running" ||
		app.ContainerHealth != "healthy" || len(app.Ports) != 1 || app.Ports[0] != 18080 {
		t.Fatalf("card = %+v", app)
	}
	if live.gotApp != "demo" || live.gotName != "saopanel-demo" {
		t.Fatalf("live lookup = %q/%q", live.gotApp, live.gotName)
	}
}

func TestSuccessfulDockerInstallUsesLiveStatusNotPanelSocket(t *testing.T) {
	dir := t.TempDir()
	manifests := filepath.Join(dir, "manifests")
	if err := os.MkdirAll(manifests, 0o755); err != nil {
		t.Fatal(err)
	}
	yaml := `id: demo
name: Demo
version: 2.0.0
build: sao-r2
runtime: docker
docker:
  image: alpine:3.20
uninstall:
  keep: ["{data}"]
`
	if err := os.WriteFile(filepath.Join(manifests, "demo.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	st := newMemoryState()
	st.rec["demo"] = state.Record{ID: "demo", Version: "2.0.0", Build: "sao-r2", State: state.Installing}
	live := &fakeContainerStatus{value: ContainerStatus{State: "running"}}
	m := New(Deps{
		State: st, ManifestDir: manifests, AppsRoot: filepath.Join(dir, "apps"),
		Jobs: &fakeQueue{job: jobs.Job{
			ID: "j1", Kind: jobs.KindAppInstall, Target: "demo",
			Status: jobs.StatusSucceeded, CreatedAt: time.Now(),
		}},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	m.SetContainerStatus(live)
	apps, err := m.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if apps[0].State != string(state.Running) || apps[0].Progress != nil ||
		apps[0].ContainerState != "running" {
		t.Fatalf("card = %+v", apps[0])
	}
}
