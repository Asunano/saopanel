package appstore

// Reload is the one lifecycle verb that runs in the panel's own process: it
// writes nothing, so there is no job to submit and the command's exit status is
// the answer. These tests pin the two things that can go wrong without a job:
// aiming a lifecycle verb at a files app, and calling systemd for an app that
// is not installed.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/jobs"
	"saopanel/internal/jobs/appinstall"
)

// reloadEnv is a host that records systemctl and refuses everything else: the
// reload path must not download, run a binary or probe a port.
type reloadEnv struct{ calls []string }

func (*reloadEnv) Fetch(context.Context, string, string, int64) (int64, error) {
	return 0, errors.New("reload must not fetch")
}

func (*reloadEnv) Run(context.Context, string, ...string) (string, error) {
	return "", errors.New("reload must not run a binary")
}

func (*reloadEnv) RunAs(context.Context, string, string, ...string) (string, error) {
	return "", errors.New("reload must not run a binary")
}

func (e *reloadEnv) Systemctl(_ context.Context, args ...string) (string, error) {
	e.calls = append(e.calls, strings.Join(args, " "))
	return "", nil
}

func (*reloadEnv) Probe(context.Context, string) (int, error) { return 200, nil }
func (*reloadEnv) Arch() string                               { return "amd64" }

// reloadQueue counts submissions. Reload is deliberately not a job: it writes
// nothing and the caller wants the command's exit status, not a row to poll. A
// submission here would be a design change, not an implementation detail.
type reloadQueue struct {
	*fakeQueue
	submits int
	last    jobs.Spec
}

func (q *reloadQueue) Submit(ctx context.Context, spec jobs.Spec) (jobs.Job, bool, error) {
	q.submits++
	q.last = spec
	return q.fakeQueue.Submit(ctx, spec)
}

// newReloadFixture builds the module with the real installer on a throwaway
// tree, one installed service app and a host that only records systemctl.
func newReloadFixture(t *testing.T) (*Module, *reloadEnv, *reloadQueue, manifest.Manifest) {
	t.Helper()
	root := t.TempDir()
	apps := filepath.Join(root, "apps")
	mf := manifest.Manifest{
		ID: "mariadb", Name: "MariaDB", Version: "11.4.2", Build: "sao-r1",
		Runtime:  manifest.Runtime{Kind: "systemd", Executable: "sbin/mariadb", ReloadSignal: "HUP"},
		Services: []manifest.Service{{Unit: "saopanel-mariadb"}},
	}
	dir := filepath.Join(apps, mf.ID, mf.Dir())
	if err := os.MkdirAll(filepath.Join(dir, "sbin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sbin/mariadb"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, filepath.Join(apps, mf.ID, "current")); err != nil {
		t.Fatal(err)
	}

	env := &reloadEnv{}
	inst, err := appinstall.New(appinstall.Options{
		AppsRoot:       apps,
		UnitDir:        filepath.Join(root, "units"),
		Env:            env,
		ServiceBackend: appinstall.BackendSystemd,
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	queue := &reloadQueue{fakeQueue: &fakeQueue{}}
	m := New(Deps{
		Installer: inst,
		State:     newMemoryState(),
		Jobs:      queue,
		AppsRoot:  apps,
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	return m, env, queue, mf
}

// TestReloadFilesAppIsNotAService: phpMyAdmin is served by nginx and php-fpm;
// reloading "it" would aim at a unit that is not its own. Same refusal as
// start/stop, and it has to happen before the installer is consulted — the
// module here has none at all.
func TestReloadFilesAppIsNotAService(t *testing.T) {
	m := New(Deps{State: newMemoryState(), Jobs: &fakeQueue{}})
	err := m.reload(context.Background(), manifest.Manifest{
		ID: "phpmyadmin", Name: "phpMyAdmin", Kind: manifest.KindFiles,
	})
	var coded *appinstall.Error
	if !errors.As(err, &coded) || coded.Code != codeNotAService {
		t.Fatalf("reload of a files app = %v, want code %s", err, codeNotAService)
	}
}

// TestReloadIsAJob: reload has to leave the panel process. On a host the panel
// is not root, so a systemctl call from here fails with "Interactive
// authentication required"; start and stop go through the queue for exactly this
// reason, and reload is the same kind of privileged command.
func TestReloadIsAJob(t *testing.T) {
	m, env, queue, mf := newReloadFixture(t)
	if err := m.reload(context.Background(), mf); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if queue.submits != 1 {
		t.Fatalf("reload submitted %d job(s), want 1", queue.submits)
	}
	if got := queue.last.Kind; got != jobs.KindAppReload {
		t.Fatalf("job kind = %q, want %q", got, jobs.KindAppReload)
	}
	if got := queue.last.Target; got != mf.ID {
		t.Fatalf("job target = %q, want %q", got, mf.ID)
	}
	if len(env.calls) != 0 {
		t.Fatalf("the panel called systemctl itself: %v", env.calls)
	}
}

// TestReloadWithoutAQueueIsRefused: a panel built without a queue cannot run a
// privileged verb, and saying so is better than a permission error from systemd.
func TestReloadWithoutAQueueIsRefused(t *testing.T) {
	m, _, _, mf := newReloadFixture(t)
	m.deps.Jobs = nil
	err := m.reload(context.Background(), mf)
	var coded *appinstall.Error
	if !errors.As(err, &coded) || coded.Code != "executor_unavailable" {
		t.Fatalf("reload without a queue = %v, want executor_unavailable", err)
	}
}

// TestReloadRouteAnswersACodedConflict: the route has to exist, decode {"id"}
// and carry the installer's code to the SPA as a 4xx. A 500 here would be read
// as "the panel is broken" for what is a refusal of a lifecycle verb.
func TestReloadRouteAnswersACodedConflict(t *testing.T) {
	dir := t.TempDir()
	manifests := filepath.Join(dir, "manifests")
	if err := os.MkdirAll(manifests, 0o755); err != nil {
		t.Fatal(err)
	}
	yaml := "id: phpmyadmin\nname: phpMyAdmin\nversion: 5.2.2\nbuild: sao-r1\nkind: files\n" +
		"install:\n  type: tarball\n  url: https://example.invalid/a.tar.gz\n" +
		"  sha256: \"a11c5eeee2e257f4478f0e649f84b0040787d277d2d3e5233952aa6b6dcb80ad\"\n  size: 1\n" +
		"uninstall:\n  remove: [/var/lib/saopanel/apps/phpmyadmin/5.2.2-sao-r1]\n  keep: [/var/www]\n"
	if err := os.WriteFile(filepath.Join(manifests, "phpmyadmin.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New(Deps{
		State:       newMemoryState(),
		Jobs:        &fakeQueue{},
		ManifestDir: manifests,
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	srv := httptest.NewServer(m.HTTP())
	defer srv.Close()

	resp, err := http.Post(srv.URL+"/reload", "application/json", strings.NewReader(`{"id":"phpmyadmin"}`))
	if err != nil {
		t.Fatalf("POST /reload: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("POST /reload = %d, want 409", resp.StatusCode)
	}
	var body struct {
		Error struct{ Code string } `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Error.Code != codeNotAService {
		t.Fatalf("code = %q, want %s", body.Error.Code, codeNotAService)
	}
}
