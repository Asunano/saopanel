package agentcore

// P4b-4 tests. No test installs anything: the executor's contract starts at the
// row and ends at the scope spec, so every case here is a spec the parent can
// reject or a frame the drain can write. The one exception is the registration
// test, which reads runner.executors directly.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/jobrepo"
	"saopanel/internal/jobs/appinstall"
	"saopanel/pkg/protocol"
)

// TestAppstoreRunMapsKinds pins the six kinds and the wire kind each becomes.
func TestAppstoreRunMapsKinds(t *testing.T) {
	cases := []struct {
		kind   string
		action string
		want   JobKind
	}{
		{"appstore.install", "install", KindAppInstall},
		{"appstore.upgrade", "upgrade", KindAppInstall},
		{"appstore.start", "start", KindAppStart},
		{"appstore.stop", "stop", KindAppStop},
		{"appstore.reload", "reload", KindAppReload},
		{"appstore.uninstall", "uninstall", KindAppUninstall},
	}
	for _, c := range cases {
		t.Run(c.kind, func(t *testing.T) {
			job := jobrepo.Job{ID: "j_map", Kind: c.kind,
				SpecJSON: fmt.Sprintf(`{"app_id":"alpha","action":%q}`, c.action)}
			run, err := appstoreRun(job)
			if err != nil {
				t.Fatalf("appstoreRun: %v", err)
			}
			if run.ID != job.ID {
				t.Fatalf("run id = %q, want %q", run.ID, job.ID)
			}
			if run.Kind != string(c.want) {
				t.Fatalf("run kind = %q, want %q", run.Kind, c.want)
			}
			if run.App != "alpha" {
				t.Fatalf("run app = %q, want alpha", run.App)
			}
			// 0 keeps the scope's two-hour cap; a panel click has no budget.
			if run.RuntimeMaxSec != 0 {
				t.Fatalf("runtime_max = %d, want 0", run.RuntimeMaxSec)
			}
		})
	}
}

// TestAppstoreRunRejectsBadSpec covers every reason the parent refuses a row
// before a scope is started.
func TestAppstoreRunRejectsBadSpec(t *testing.T) {
	cases := []struct {
		name string
		job  jobrepo.Job
		want string
	}{
		{"empty spec", jobrepo.Job{ID: "j", Kind: "appstore.install"}, "spec is empty"},
		{"unparsable spec", jobrepo.Job{ID: "j", Kind: "appstore.install",
			SpecJSON: `{"app_id":`}, "parse job spec"},
		{"missing app id", jobrepo.Job{ID: "j", Kind: "appstore.install",
			SpecJSON: `{"action":"install"}`}, "no app_id"},
		{"path separator", jobrepo.Job{ID: "j", Kind: "appstore.install",
			SpecJSON: `{"app_id":"../nginx","action":"install"}`}, "path separator"},
		{"traversal", jobrepo.Job{ID: "j", Kind: "appstore.install",
			SpecJSON: `{"app_id":"..","action":"install"}`}, "not an app name"},
		{"action mismatch", jobrepo.Job{ID: "j", Kind: "appstore.install",
			SpecJSON: `{"app_id":"nginx","action":"uninstall"}`}, "does not match"},
		{"missing action", jobrepo.Job{ID: "j", Kind: "appstore.stop",
			SpecJSON: `{"app_id":"nginx"}`}, "does not match"},
		{"unknown kind", jobrepo.Job{ID: "j", Kind: "appstore.restart",
			SpecJSON: `{"app_id":"nginx","action":"restart"}`}, "unknown job kind"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			run, err := appstoreRun(c.job)
			if err == nil {
				t.Fatalf("appstoreRun accepted the row and produced %+v", run)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error = %q, want it to contain %q", err, c.want)
			}
		})
	}
}

// TestRegisterAppstoreExecutors pins the wiring: six kinds, and registration
// still happens on an agent with no app paths, where the job can only fail at
// execution.
func TestRegisterAppstoreExecutors(t *testing.T) {
	fx := newRunnerFixture(t)
	RegisterAppstoreExecutors(&Agent{}, fx.runner, nil)
	want := []string{
		"appstore.install", "appstore.upgrade", "appstore.start",
		"appstore.stop", "appstore.reload", "appstore.uninstall",
	}
	if len(fx.runner.executors) != len(want) {
		t.Fatalf("registered %d kinds, want %d: %v",
			len(fx.runner.executors), len(want), fx.runner.kinds())
	}
	for _, kind := range want {
		if _, ok := fx.runner.executor(kind); !ok {
			t.Errorf("kind %q was not registered", kind)
		}
	}
}

// TestAppstoreExecutorFailsBadSpec runs the executor through the real runner:
// the row must end failed with the parse reason, and no panic may escape.
func TestAppstoreExecutorFailsBadSpec(t *testing.T) {
	cases := []struct {
		name string
		spec string
		want string
	}{
		{"unparsable", `{"app_id":`, "parse job spec"},
		{"missing app id", `{"action":"install"}`, "no app_id"},
		{"action mismatch", `{"app_id":"nginx","action":"stop"}`, "does not match"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fx := newRunnerFixture(t)
			RegisterAppstoreExecutors(&Agent{}, fx.runner, nil)
			fx.create(t, jobrepo.Job{ID: "j_bad", Kind: "appstore.install", SpecJSON: c.spec})
			fx.runOnce(t)
			job := fx.get(t, "j_bad")
			wantJobStatus(t, job, jobrepo.StatusFailed)
			if !strings.Contains(job.Message, c.want) {
				t.Fatalf("message = %q, want it to contain %q", job.Message, c.want)
			}
			if !strings.Contains(fx.logText(t, "j_bad"), "runner finished status=failed") {
				t.Fatalf("log = %q, want the failed finish line", fx.logText(t, "j_bad"))
			}
		})
	}
}

// TestDrainAppstoreFrames checks the relay's two frame kinds reach the row and
// that empty level/stream fall back to the store's defaults.
func TestDrainAppstoreFrames(t *testing.T) {
	fx := newRunnerFixture(t)
	fx.create(t, jobrepo.Job{ID: "j_drain", Kind: "appstore.install"})
	job, err := fx.repo.ClaimNext(context.Background())
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	jc := &JobContext{Job: job, repo: fx.repo}

	out := make(chan protocol.Frame, 4)
	out <- protocol.Frame{Type: protocol.TypeJobLog, JobLog: &protocol.JobLog{
		ID: "j_drain", Level: "error", Stream: "stderr", Line: "boom"}}
	out <- protocol.Frame{Type: protocol.TypeJobProgress, JobProgress: &protocol.JobProgress{
		ID: "j_drain", Percent: 42, Message: "copying"}}
	out <- protocol.Frame{Type: protocol.TypeJobLog, JobLog: &protocol.JobLog{
		ID: "j_drain", Line: "plain"}}
	close(out)
	drainAppstoreFrames(context.Background(), jc, out)

	lines, err := fx.repo.Logs(context.Background(), "j_drain", 0, 10)
	if err != nil {
		t.Fatalf("logs: %v", err)
	}
	got := map[string]jobrepo.LogLine{}
	for _, l := range lines {
		got[l.Line] = l
	}
	if l, ok := got["boom"]; !ok || l.Level != "error" || l.Stream != "stderr" {
		t.Fatalf("stderr line = %+v, want it kept with its level and stream", got["boom"])
	}
	if l, ok := got["plain"]; !ok || l.Level != "info" || l.Stream != "stdout" {
		t.Fatalf("plain line = %+v, want the defaults", got["plain"])
	}
	after := fx.get(t, "j_drain")
	if after.Progress != 42 || after.Message != "copying" {
		t.Fatalf("progress = %d/%q, want 42/copying", after.Progress, after.Message)
	}
}

// appstoreAgent is the least an appstore executor needs from an agent: the
// per-app registry it claims in. The data dir is a temp dir so a run that
// wrongly starts a scope cannot write into the checkout.
func appstoreAgent(t *testing.T) *Agent {
	t.Helper()
	return &Agent{jobs: newJobRegistry(), opts: Options{DataDir: t.TempDir()}}
}

// TestAppstoreExecutorRefusesBusyApp: a websocket run already holds the app, so
// the queued row must fail with app_busy before any scope starts. The refused
// job neither steals the claim nor releases the holder's.
func TestAppstoreExecutorRefusesBusyApp(t *testing.T) {
	fx := newRunnerFixture(t)
	a := appstoreAgent(t)
	holder := fx.create(t, jobrepo.Job{ID: "j_holder", Kind: "appstore.install",
		Target: "alpha", Status: jobrepo.StatusRunning})
	if !a.jobs.claim("alpha", holder.ID) {
		t.Fatal("the holder could not claim a free app")
	}
	RegisterAppstoreExecutors(a, fx.runner, nil)
	fx.create(t, jobrepo.Job{ID: "j_job", Kind: "appstore.start",
		Target: "alpha", SpecJSON: `{"app_id":"alpha","action":"start"}`})
	fx.runOnce(t)

	job := fx.get(t, "j_job")
	wantJobStatus(t, job, jobrepo.StatusFailed)
	if !strings.Contains(job.Message, appinstall.CodeBusy) {
		t.Fatalf("message = %q, want it to name %s", job.Message, appinstall.CodeBusy)
	}
	if a.jobs.claim("alpha", "j_other") {
		t.Fatal("the refused job took the app from its holder")
	}
	// runScopedJob creates the job dir before it starts anything: its absence is
	// the evidence that the conflict returned before the scope.
	if _, err := os.Stat(filepath.Join(a.opts.DataDir, "jobs", "j_job")); !os.IsNotExist(err) {
		t.Fatalf("job dir exists (stat error %v): runScopedJob ran for a refused job", err)
	}
	a.jobs.release("alpha", holder.ID)
	if !a.jobs.claim("alpha", "j_after") {
		t.Fatal("the app stayed claimed after the holder released it")
	}
}

// TestAppstoreExecutorReleasesApp: a run that fails still gives the app back.
// The data dir is a regular file, so runScopedJob stops at its first step and
// the test never depends on systemd; the point is the deferred release.
func TestAppstoreExecutorReleasesApp(t *testing.T) {
	a := appstoreAgent(t)
	blocked := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatalf("write the blocking file: %v", err)
	}
	a.opts.DataDir = blocked
	run := jobrepo.Job{ID: "j_run", Kind: "appstore.start",
		SpecJSON: `{"app_id":"alpha","action":"start"}`}
	if _, err := appstoreExecutor(a, nil)(context.Background(), &JobContext{Job: run}); err == nil {
		t.Fatal("executor succeeded with a data dir that is a file")
	}
	if !a.jobs.claim("alpha", "j_after") {
		t.Fatal("the app is still claimed after the failed run")
	}
}

// TestAppstoreExecutorValidatesBeforeClaim: the spec is checked before the app
// is claimed, so a row the parent rejects answers its own reason even when the
// app is busy. A conflict is never reported for work that would not have run.
func TestAppstoreExecutorValidatesBeforeClaim(t *testing.T) {
	a := appstoreAgent(t)
	if !a.jobs.claim("alpha", "j_holder") {
		t.Fatal("the holder could not claim a free app")
	}
	cases := []struct {
		name   string
		app    string
		action string
		want   string
	}{
		{"path separator", "../alpha", appActionStart, "path separator"},
		{"action mismatch", "alpha", appActionStop, "does not match"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			job := jobrepo.Job{ID: "j_bad", Kind: appJobKind(appActionStart),
				SpecJSON: fmt.Sprintf(`{"app_id":%q,"action":%q}`, c.app, c.action)}
			_, err := appstoreExecutor(a, nil)(context.Background(), &JobContext{Job: job})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error = %v, want it to contain %q", err, c.want)
			}
			if strings.Contains(err.Error(), appinstall.CodeBusy) {
				t.Fatalf("error = %v, want the spec reason, not %s", err, appinstall.CodeBusy)
			}
		})
	}
}
