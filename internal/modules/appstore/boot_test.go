package appstore

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/appstore/state"
	"saopanel/internal/jobs"
)

// bootRunner is still used by job tests for the Running probe; boot recovery
// itself must never call Start directly.
type bootRunner struct {
	running   map[string]bool
	startErr  map[string]error
	reloadErr map[string]error
	started   []string
	reloaded  []string
	cleaned   []string
	startedCh chan string
}

func (r *bootRunner) Start(_ context.Context, mf manifest.Manifest) error {
	r.started = append(r.started, mf.ID)
	if r.startedCh != nil {
		select {
		case r.startedCh <- mf.ID:
		default:
		}
	}
	return r.startErr[mf.ID]
}

func (r *bootRunner) Running(_ context.Context, mf manifest.Manifest) (bool, error) {
	return r.running[mf.ID], nil
}

func (r *bootRunner) Reload(_ context.Context, mf manifest.Manifest) error {
	r.reloaded = append(r.reloaded, mf.ID)
	return r.reloadErr[mf.ID]
}

func (r *bootRunner) Cleanup(_ context.Context, mf manifest.Manifest) {
	r.cleaned = append(r.cleaned, mf.ID)
}

// bootQueue records the app_start jobs submitted by boot recovery.
type bootQueue struct {
	mu      sync.Mutex
	submits []jobs.Spec
	fail    map[string]error
	ch      chan string
}

func (q *bootQueue) Submit(_ context.Context, spec jobs.Spec) (jobs.Job, bool, error) {
	q.mu.Lock()
	q.submits = append(q.submits, spec)
	q.mu.Unlock()
	if q.ch != nil {
		select {
		case q.ch <- spec.Target:
		default:
		}
	}
	if err := q.fail[spec.Target]; err != nil {
		return jobs.Job{}, false, err
	}
	return jobs.Job{ID: "job-" + spec.Target, Kind: spec.Kind, Target: spec.Target,
		Status: jobs.StatusQueued}, true, nil
}

func (q *bootQueue) List(context.Context, int) ([]jobs.Job, error) { return nil, nil }
func (q *bootQueue) Cancel(context.Context, string) (jobs.Job, error) {
	return jobs.Job{}, nil
}
func (q *bootQueue) ExecutorReady() bool { return true }

func (q *bootQueue) targets() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]string, 0, len(q.submits))
	for _, s := range q.submits {
		out = append(out, s.Target)
	}
	return out
}

const bootSHA = "a11c5eeee2e257f4478f0e649f84b0040787d277d2d3e5233952aa6b6dcb80ad"

// writeBootManifest writes the smallest valid manifest for one boot case.
func writeBootManifest(t *testing.T, dir, id string, files bool) {
	t.Helper()
	body := "id: " + id + "\nname: " + id + "\nversion: 1.0.0\nbuild: sao-r1\n"
	if files {
		body += "kind: files\nports: [8081]\n"
	} else {
		body += "runtime:\n  kind: systemd\n  executable: sbin/" + id + "\n" +
			"services:\n  - unit: saopanel-" + id + "\n    ports: [80]\n"
	}
	body += "install:\n  type: tarball\n" +
		"  url: https://example.invalid/" + id + "-1.0.0-sao-r1-linux-amd64.tar.gz\n" +
		"  sha256: \"" + bootSHA + "\"\n  size: 1\n" +
		"uninstall:\n  remove:\n    - \"{prefix}\"\n"
	if err := os.WriteFile(filepath.Join(dir, id+".yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newBootModule(t *testing.T, records map[string]state.State, manifests map[string]bool) (*Module, *bootRunner) {
	t.Helper()
	dir := t.TempDir()
	for id, files := range manifests {
		writeBootManifest(t, dir, id, files)
	}
	st := newMemoryState()
	for id, recState := range records {
		st.rec[id] = state.Record{ID: id, State: recState}
	}
	runner := &bootRunner{
		running:   map[string]bool{},
		startErr:  map[string]error{},
		reloadErr: map[string]error{},
	}
	q := &bootQueue{fail: map[string]error{}}
	m := New(Deps{
		Installer:   runner,
		State:       st,
		Jobs:        q,
		ManifestDir: dir,
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	return m, runner
}

func TestStartRunningAppsSubmitsStartJobs(t *testing.T) {
	m, runner := newBootModule(t,
		map[string]state.State{"mariadb": state.Running, "nginx": state.Running},
		map[string]bool{"mariadb": false, "nginx": false})

	m.startRunningApps(context.Background())

	targets := m.deps.Jobs.(*bootQueue).targets()
	sort.Strings(targets)
	if len(targets) != 2 || targets[0] != "mariadb" || targets[1] != "nginx" {
		t.Fatalf("submitted targets = %v, want mariadb and nginx", targets)
	}
	if len(runner.started) != 0 {
		t.Fatalf("boot called Installer.Start directly: %v", runner.started)
	}
}

func TestStartBootLaunchesTheBootPass(t *testing.T) {
	m, _ := newBootModule(t,
		map[string]state.State{"nginx": state.Running},
		map[string]bool{"nginx": false})
	q := m.deps.Jobs.(*bootQueue)
	q.ch = make(chan string, 1)

	m.StartBoot(context.Background())

	select {
	case got := <-q.ch:
		if got != "nginx" {
			t.Fatalf("boot submitted %q, want nginx", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("StartBoot did not submit the boot pass")
	}
}

func TestStartRunningAppsSkipsStopped(t *testing.T) {
	m, _ := newBootModule(t,
		map[string]state.State{"nginx": state.Stopped},
		map[string]bool{"nginx": false})

	m.startRunningApps(context.Background())

	if got := m.deps.Jobs.(*bootQueue).targets(); len(got) != 0 {
		t.Fatalf("submitted stopped app: %v", got)
	}
}

func TestStartRunningAppsRetriesExecutorUnavailable(t *testing.T) {
	m, _ := newBootModule(t,
		map[string]state.State{"mariadb": state.Stopped},
		map[string]bool{"mariadb": false})
	st := m.deps.State.(*memoryState)
	st.rec["mariadb"] = state.Record{
		ID: "mariadb", State: state.Stopped, Message: "executor_unavailable",
	}

	m.startRunningApps(context.Background())

	if got := m.deps.Jobs.(*bootQueue).targets(); len(got) != 1 || got[0] != "mariadb" {
		t.Fatalf("retryable stopped app submitted %v, want mariadb", got)
	}
}

func TestStartRunningAppsSkipsFiles(t *testing.T) {
	m, _ := newBootModule(t,
		map[string]state.State{"phpmyadmin": state.Running},
		map[string]bool{"phpmyadmin": true})

	m.startRunningApps(context.Background())

	if got := m.deps.Jobs.(*bootQueue).targets(); len(got) != 0 {
		t.Fatalf("submitted a files app: %v", got)
	}
}

func TestStartRunningAppsContinuesAfterSubmitFailure(t *testing.T) {
	m, runner := newBootModule(t,
		map[string]state.State{"mariadb": state.Running, "nginx": state.Running},
		map[string]bool{"mariadb": false, "nginx": false})
	q := m.deps.Jobs.(*bootQueue)
	q.fail["mariadb"] = errors.New("queue unavailable")

	m.startRunningApps(context.Background())

	targets := q.targets()
	sort.Strings(targets)
	if len(targets) != 2 || targets[0] != "mariadb" || targets[1] != "nginx" {
		t.Fatalf("submitted targets = %v, want the failed app tried and nginx still submitted", targets)
	}
	if len(runner.started) != 0 {
		t.Fatalf("boot fell back to Installer.Start: %v", runner.started)
	}
}

func TestStartBootWithoutQueueIsNoop(t *testing.T) {
	m := New(Deps{State: newMemoryState(), ManifestDir: t.TempDir()})
	m.StartBoot(context.Background())
}
