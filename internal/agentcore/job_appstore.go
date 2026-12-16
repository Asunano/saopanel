package agentcore

// P4b-4: the executor half of the appstore node jobs. api_apps_write.go queues
// one "appstore.<action>" row per lifecycle click; this file turns that row
// into the protocol.JobRun every app job already uses and runs it through
// runScopedJob, the one door that starts a scope child.
//
// Decisions worth knowing before extending it:
//
//   - The action is in both the kind and the spec. Both are checked against
//     each other: a row whose kind says install and whose spec says uninstall
//     is a bug in the writer, and running either half would be a guess.
//   - upgrade maps to app_install. The child decides from the manifest and the
//     installed tree whether that is a first install or a version swap; there
//     is no third verb to invent here.
//   - Frames are drained on a goroutine with a buffered channel. runScopedJob's
//     relay blocks when it sends, so the channel must never fill: waiting for
//     the run in the same goroutine that drains it would deadlock on itself.
//   - Cancellation stays with runScopedJob: it kills the scope when the runner's
//     ctx ends, and this executor opens no second cancel path.
//   - The per-app lock is the agent's jobRegistry, the same one handleJobRun
//     takes for a websocket run. The executor claims the app before the scope
//     starts and releases it when the run returns, so a link request and a
//     queued row for one app never run at once.
//   - A successful MariaDB/PostgreSQL install, upgrade or start is followed by
//     the P9-2 registry hook (db_program_register.go): the installed program
//     gets its managed server row and, when the package or the engine's local
//     auth offers one, a verified admin DSN. The hook's failure is a job log
//     line, never a failed install: the app that installed and started is
//     still a working app, and the card offers the explicit initialize
//     action instead.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/core/appstorerepo"
	"saopanel/internal/core/databaserepo"
	"saopanel/internal/core/jobrepo"
	"saopanel/internal/core/rt"
	"saopanel/internal/core/store"
	"saopanel/internal/jobs/appinstall"
	"saopanel/pkg/protocol"
)

// appstoreFrameBuffer is the backlog between the scope relay and the drain. The
// relay blocks until a frame is taken, so a few dozen slots are all the drain
// needs to keep the child moving while a database write is in flight.
const appstoreFrameBuffer = 64

// appstoreActions is the single table tying a node job kind to its action word.
// The kind is built with appJobKind, so the writer and this executor cannot
// drift apart.
var appstoreActions = map[string]string{
	appJobKind(appActionInstall):   appActionInstall,
	appJobKind(appActionUpgrade):   appActionUpgrade,
	appJobKind(appActionStart):     appActionStart,
	appJobKind(appActionStop):      appActionStop,
	appJobKind(appActionReload):    appActionReload,
	appJobKind(appActionUninstall): appActionUninstall,
}

// appstoreWireKind maps an action to the scope kind it runs as. uninstall owns
// the tree's removal; install and upgrade share app_install; the rest are the
// unit verbs. The action word decides, never the row's kind string: the two are
// already checked to agree by appstoreRun.
func appstoreWireKind(action string) (JobKind, bool) {
	switch action {
	case appActionInstall, appActionUpgrade:
		return KindAppInstall, true
	case appActionUninstall:
		return KindAppUninstall, true
	case appActionStart:
		return KindAppStart, true
	case appActionStop:
		return KindAppStop, true
	case appActionReload:
		return KindAppReload, true
	}
	return "", false
}

// appstoreRun turns one claimed row into the scope run.
//
// RuntimeMaxSec stays 0: an app job's budget is the scope's own two-hour cap
// (jobs.ScopeRuntime), and an install that needs a longer one is a manifest
// problem, not a knob the panel should set per click.
func appstoreRun(job jobrepo.Job) (protocol.JobRun, error) {
	action, ok := appstoreActions[job.Kind]
	if !ok {
		return protocol.JobRun{}, fmt.Errorf("appstore: unknown job kind %q", job.Kind)
	}
	var spec appActionSpec
	if err := appstoreSpec(job.SpecJSON, &spec); err != nil {
		return protocol.JobRun{}, err
	}
	if spec.Action != action {
		return protocol.JobRun{}, fmt.Errorf(
			"appstore: spec action %q does not match kind %q", spec.Action, job.Kind)
	}
	kind, _ := appstoreWireKind(action)
	// Keeping data is the safe default: an old spec (or a body that said
	// nothing) must not delete a database's data directory.
	keepData := true
	explicit := spec.KeepData != nil
	if explicit {
		keepData = *spec.KeepData
	}
	return protocol.JobRun{
		ID: job.ID, Kind: string(kind), App: spec.AppID,
		KeepData:   keepData && action == appActionUninstall,
		DeleteData: action == appActionUninstall && explicit && !keepData,
	}, nil
}

// appstoreSpec decodes the row's spec_json into the same shape the write
// surface stored. An absent spec or a missing app id fails here: a scope child
// would only report the same thing later, after a directory and a process.
func appstoreSpec(raw string, spec *appActionSpec) error {
	if strings.TrimSpace(raw) == "" {
		return errors.New("appstore: job spec is empty")
	}
	if err := json.Unmarshal([]byte(raw), spec); err != nil {
		return fmt.Errorf("appstore: parse job spec: %w", err)
	}
	return appstoreAppID(spec.AppID)
}

// appstoreAppID rejects an id that could name a path outside the app tree. The
// child re-checks the id against its own manifests; this is the parent's cheap
// gate so an obviously bad row never starts a scope.
func appstoreAppID(id string) error {
	switch {
	case id == "":
		return errors.New("appstore: job spec has no app_id")
	case strings.ContainsAny(id, `/\`):
		return fmt.Errorf("appstore: app_id %q contains a path separator", id)
	case id == "." || id == ".." || strings.Contains(id, ".."):
		return fmt.Errorf("appstore: app_id %q is not an app name", id)
	case len(id) > 128:
		return fmt.Errorf("appstore: app_id is longer than 128 bytes")
	}
	return nil
}

// RegisterAppstoreExecutors wires the six lifecycle kinds onto runner. Call it
// after NewJobRunner and before Run.
//
// Registration is unconditional. A node without app paths still answers an app
// job with the child's own error instead of the runner's "no executor for
// kind": a misconfigured data directory is visible in the job's log, which is
// where an operator looks, and the runner should not be blamed for it.
func RegisterAppstoreExecutors(a *Agent, r *JobRunner, db *store.DB) {
	if r == nil {
		return
	}
	if a == nil {
		if r.log != nil {
			r.log.Warn("appstore executors registered without an agent")
		}
	} else if a.appPaths.ManifestDir == "" || a.appPaths.AppsRoot == "" || a.appPaths.UnitDir == "" {
		a.warnAppstorePaths()
	}
	registrar := databaseProgramRegistrarFor(a, db)
	ledger := appstoreLedgerFromDB(a, db)
	for kind := range appstoreActions {
		r.Register(kind, appstoreExecutorFor(a, registrar, ledger))
	}
}

// databaseProgramRegistrarFor wires the P9-2 install hook onto this agent. A
// nil result (no agent, no node database) keeps every lifecycle job working and
// simply skips the registry step.
func databaseProgramRegistrarFor(a *Agent, db *store.DB) *databaseProgramRegistrar {
	if a == nil || db == nil || db.SQL() == nil {
		return nil
	}
	root := agentRoot(a.opts)
	return newDatabaseProgramRegistrar(root, a.appPaths.ManifestDir,
		databaserepo.New(db.SQL(), a.NodeID(), time.Now), newDatabaseSecrets(root), a.log)
}

// warnAppstorePaths says which of the three app directories is missing. The
// registration still happens; the first app job then fails with the spec error
// the child reports.
func (a *Agent) warnAppstorePaths() {
	if a.log == nil {
		return
	}
	a.log.Warn("appstore executors registered without app paths",
		"manifest_dir", a.appPaths.ManifestDir,
		"apps_root", a.appPaths.AppsRoot,
		"unit_dir", a.appPaths.UnitDir)
}

// appstoreExecutor builds the JobExecutor for the six kinds. Each kind gets its
// own closure over the same agent; the kind itself is read from the claimed
// row, so one implementation serves all six.
//
// The per-app lock is taken here, before runScopedJob, with the same registry
// the websocket path uses in handleJobRun: a queued row and a live link request
// for one app are the same conflict, and only this registry sees both. A job
// that cannot take the app fails with app_busy instead of starting a scope, and
// the release is deferred so a failed or panicking run never leaves the app
// claimed. The lock is taken after appstoreRun: a row whose spec the parent
// rejects has no app to claim.
func appstoreExecutor(a *Agent, registrar *databaseProgramRegistrar) JobExecutor {
	return appstoreExecutorFor(a, registrar, appstoreLedger(a))
}

// appstoreExecutorFor is the implementation with the ledger injected. Keeping
// the two-argument wrapper means existing callers and tests keep working while
// production registration can bind the runner's own database handle.
func appstoreExecutorFor(a *Agent, registrar *databaseProgramRegistrar,
	ledger *appstorerepo.Repo) JobExecutor {
	return func(ctx context.Context, jc *JobContext) (Result, error) {
		if a == nil || jc == nil {
			return Result{}, errors.New("appstore: no agent to run the job")
		}
		run, err := appstoreRun(jc.Job)
		if err != nil {
			return Result{}, err
		}
		if !a.jobs.claim(run.App, run.ID) {
			return Result{}, fmt.Errorf("%s: another job is already running for app %s",
				appinstall.CodeBusy, run.App)
		}
		defer a.jobs.release(run.App, run.ID)
		action, _ := appstoreActions[jc.Job.Kind]
		if err := markAppstoreAction(ctx, a, ledger, action, run.App); err != nil {
			appstoreLogger(a).Warn("appstore: mark run started", "app", run.App,
				"action", action, "err", err)
		}
		res := a.runAppstoreJob(ctx, jc, run)
		settleAppstoreJob(ctx, a, ledger, action, run.App, okResult{ok: res.OK, message: res.Msg})
		if res.OK {
			appstoreRegisterDatabaseProgram(ctx, jc, registrar, run.App)
			return Result{ExitCode: res.ExitCode}, nil
		}
		msg := res.Msg
		if msg == "" {
			msg = "app action failed"
			if res.Code != "" {
				msg += " (" + res.Code + ")"
			}
		}
		return Result{ExitCode: res.ExitCode}, errors.New(msg)
	}
}

// runAppstoreJob runs the scope and drains its frames until the relay is done.
// The channel is buffered and closed only after runScopedJob returned, so the
// drain sees every frame the child produced before the terminal result.
func (a *Agent) runAppstoreJob(ctx context.Context, jc *JobContext, run protocol.JobRun) protocol.JobResult {
	out := make(chan protocol.Frame, appstoreFrameBuffer)
	done := rt.Go("agent.job.appstore."+run.ID, func(context.Context) {
		drainAppstoreFrames(ctx, jc, out)
	})
	res := a.runScopedJob(ctx, out, run)
	close(out)
	<-done
	return res
}

// drainAppstoreFrames writes progress and log frames back to the row, and
// ignores everything else: the result comes from runScopedJob's return value,
// and a frame the parent did not ask for is not worth a failure.
//
// Store errors are dropped on purpose. The row's log and progress are evidence,
// not the state machine; a failed append must not turn a successful install
// into a failed job, and a cancelled ctx makes every write here fail anyway.
func drainAppstoreFrames(ctx context.Context, jc *JobContext, out <-chan protocol.Frame) {
	for f := range out {
		switch f.Type {
		case protocol.TypeJobProgress:
			if f.JobProgress != nil {
				_ = jc.Progress(ctx, f.JobProgress.Percent, f.JobProgress.Message)
			}
		case protocol.TypeJobLog:
			if f.JobLog != nil && f.JobLog.Line != "" {
				level, stream := f.JobLog.Level, f.JobLog.Stream
				if level == "" {
					level = "info"
				}
				if stream == "" {
					stream = "stdout"
				}
				_ = jc.LogLine(ctx, level, stream, f.JobLog.Line)
			}
		}
	}
}

// appstoreRegisterDatabaseProgram runs the P9-2 registry hook after a
// successful install, upgrade or start. Start is included so a node that
// installed a database before this hook existed links its registry row on the
// next start; the hook is idempotent by design.
//
// Every failure stays in the job's own log: the install already succeeded, and
// a missing admin connection is a state the program card reports, not a reason
// to mark a running database as a failed install.
func appstoreRegisterDatabaseProgram(ctx context.Context, jc *JobContext,
	registrar *databaseProgramRegistrar, appID string) {
	if registrar == nil || jc == nil {
		return
	}
	action, _ := appstoreActions[jc.Job.Kind]
	switch action {
	case appActionInstall, appActionUpgrade, appActionStart:
	default:
		return
	}
	manifestApp, err := findDatabaseProgramManifest(registrar.manifestDir, appID)
	if err != nil {
		logAppstoreDatabaseProgram(registrar, ctx, jc, appID, nil, err)
		return
	}
	if databaseProgramEngine(manifestApp.ID, manifestApp.Name) == "" {
		return
	}
	err = registrar.RegisterInstalledProgram(ctx, manifestApp)
	logAppstoreDatabaseProgram(registrar, ctx, jc, appID, &manifestApp, err)
}

// logAppstoreDatabaseProgram reports the hook's outcome in the job log and the
// agent log, with the app id and engine only: no path, no user, no credential.
func logAppstoreDatabaseProgram(registrar *databaseProgramRegistrar, ctx context.Context,
	jc *JobContext, appID string, app *manifest.Manifest, err error) {
	engine := ""
	if app != nil {
		engine = databaseProgramEngine(app.ID, app.Name)
	}
	if err != nil {
		if registrar.log != nil {
			registrar.log.Warn("appstore: database program registration failed",
				"app", appID, "engine", engine, "err", err)
		}
		_ = jc.LogLine(ctx, "warn", "stdout",
			"database program registration failed for "+appID+": "+err.Error())
		return
	}
	if engine == "" {
		return
	}
	_ = jc.LogLine(ctx, "info", "stdout",
		"database program "+appID+" registered as managed "+engine)
}
