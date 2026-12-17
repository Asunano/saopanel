package jobs

// RunDetached is the body of `saopanel-agent run-job --spec <file>` (M2-C).
//
// The agent does not do the work: it starts this as a scope child and relays
// what it prints. The child therefore has to be self-contained — the spec
// carries every path the job needs, because there is no database queue here to
// look anything up.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/jobs/appinstall"
	"saopanel/pkg/protocol"
)

// DetachedSpec is the file the agent writes and the child reads.
type DetachedSpec struct {
	JobID string `json:"job_id"`
	Kind  string `json:"kind"`
	App   string `json:"app,omitempty"`
	// Target is the cron task id, the backup source or the scan root.
	Target  string   `json:"target,omitempty"`
	Dest    string   `json:"dest,omitempty"`
	Command []string `json:"command,omitempty"`
	// RunAs is the user the scope executes as. Empty keeps the agent's identity.
	RunAs string `json:"run_as,omitempty"`

	ManifestDir  string `json:"manifest_dir,omitempty"`
	AppsRoot     string `json:"apps_root,omitempty"`
	UnitDir      string `json:"unit_dir,omitempty"`
	DockerSocket string `json:"docker_socket,omitempty"`

	RuntimeMaxSec int `json:"runtime_max_sec,omitempty"`
	ProbeSec      int `json:"probe_sec,omitempty"`
	// MirrorMode is the agent's GitHub download mode ("auto" when absent, as
	// written by an older agent). App installs use it for artefact downloads.
	MirrorMode string `json:"mirror_mode,omitempty"`
	// Backup is the site backup payload, present only for the three site backup
	// kinds. The child gets every path and the exact configuration bytes.
	Backup   *protocol.BackupRun   `json:"backup,omitempty"`
	Database *protocol.DatabaseRun `json:"database,omitempty"`
	Cron     *protocol.CronTask    `json:"cron,omitempty"`
	// KeepData is the app uninstall's data choice; DeleteData says the choice
	// was explicit and false, so the child may remove <data>/<id>.
	KeepData   bool `json:"keep_data"`
	DeleteData bool `json:"delete_data,omitempty"`
}

// Timeout is the job's own budget, capped by the scope's 2h.
func (s DetachedSpec) Timeout() time.Duration {
	if s.RuntimeMaxSec <= 0 {
		return ScopeRuntime
	}
	d := time.Duration(s.RuntimeMaxSec) * time.Second
	if d > ScopeRuntime {
		return ScopeRuntime
	}
	return d
}

// RunDetached executes one spec with no queue and no terminal status of its
// own: progress and log lines go to the caller, and the caller decides what a
// non-zero exit means.
func RunDetached(ctx context.Context, spec DetachedSpec, rep ReportFunc, logw io.Writer) error {
	if spec.JobID == "" || spec.Kind == "" {
		return errors.New("run-job: spec needs a job id and a kind")
	}
	switch Kind(spec.Kind) {
	case KindAppInstall, KindAppUninstall, KindAppStart, KindAppStop, KindAppReload:
		return runDetachedApp(ctx, spec, rep, logw)
	case KindCronRun, KindBackup, KindScan, KindProbe:
		return execute(ctx, Spec{
			Kind: Kind(spec.Kind), Target: spec.Target, Dest: spec.Dest,
			Command: spec.Command, ProbeSec: spec.ProbeSec, Cron: spec.Cron,
		}, rep, logw)
	case KindSiteBackup, KindSiteRestore, KindSiteClone:
		return execute(ctx, Spec{
			Kind: Kind(spec.Kind), Target: spec.Target, Dest: spec.Dest,
			ProbeSec: spec.ProbeSec, Backup: spec.Backup,
		}, rep, logw)
	case KindDatabaseDump, KindDatabaseImport:
		return execute(ctx, Spec{
			Kind: Kind(spec.Kind), Database: spec.Database,
		}, rep, logw)
	default:
		return fmt.Errorf("run-job: unknown kind %q", spec.Kind)
	}
}

// runDetachedApp installs, uninstalls, starts or stops one app without touching
// the panel's state table: the panel settles the row from the job result
// (M2-B), and a second writer would only race it.
func runDetachedApp(ctx context.Context, spec DetachedSpec, rep ReportFunc, logw io.Writer) error {
	app, err := findManifest(spec.ManifestDir, spec.App)
	if err != nil {
		return err
	}
	host := appinstall.NewHost()
	host.MirrorMode = spec.MirrorMode
	inst, err := appinstall.New(appinstall.Options{
		AppsRoot: spec.AppsRoot, UnitDir: spec.UnitDir,
		DockerSocket: spec.DockerSocket,
		Env:          host, Logger: slog.New(slog.NewTextHandler(logw, nil)),
	})
	if err != nil {
		return fmt.Errorf("installer: %w", err)
	}
	step := func(pct int, msg string) {
		fmt.Fprintf(logw, "%d%% %s\n", pct, msg)
		rep(pct, msg)
	}
	switch Kind(spec.Kind) {
	case KindAppUninstall:
		err = inst.UninstallWithOptions(ctx, app, appinstall.UninstallOptions{
			KeepData: spec.KeepData, DeleteData: spec.DeleteData,
		}, step)
	case KindAppStart:
		err = inst.Start(ctx, app)
	case KindAppStop:
		err = inst.Stop(ctx, app)
	case KindAppReload:
		err = inst.Reload(ctx, app)
	default:
		err = inst.Install(ctx, app, step)
	}
	if err != nil && ctx.Err() != nil {
		// A killed install leaves unpacked trees behind; the parent cannot see
		// under the agent's tree, so the child clears what it made before it dies.
		inst.Cleanup(context.Background(), app)
	}
	return err
}

// findManifest loads one manifest out of the package directory.
func findManifest(dir, id string) (manifest.Manifest, error) {
	if id == "" {
		return manifest.Manifest{}, errors.New("run-job: app id is required")
	}
	list, err := manifest.LoadDir(dir)
	if err != nil {
		return manifest.Manifest{}, err
	}
	for _, m := range list {
		if m.ID == id {
			return m, nil
		}
	}
	return manifest.Manifest{}, fmt.Errorf("run-job: no manifest for %q", id)
}

// DetachedFrame is the JSONL the scope child writes on stdout: progress, log
// lines and exactly one result. The agent only translates these into protocol
// frames, so the child never needs the websocket.
type DetachedFrame struct {
	Type    string `json:"type"` // progress | log | result
	ID      string `json:"id"`
	Percent int    `json:"percent,omitempty"`
	Message string `json:"message,omitempty"`
	Seq     int64  `json:"seq,omitempty"`
	Level   string `json:"level,omitempty"`
	Stream  string `json:"stream,omitempty"`
	Line    string `json:"line,omitempty"`
	OK      bool   `json:"ok,omitempty"`
	Code    string `json:"code,omitempty"`
	Msg     string `json:"msg,omitempty"`
}

// Frame types.
const (
	FrameProgress = "progress"
	FrameLog      = "log"
	FrameResult   = "result"
)

// ReadDetachedSpec reads the agent's spec file.
func ReadDetachedSpec(path string) (DetachedSpec, error) {
	var spec DetachedSpec
	raw, err := os.ReadFile(path)
	if err != nil {
		return spec, err
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		return spec, fmt.Errorf("run-job spec %s: %w", path, err)
	}
	return spec, nil
}

// WriteDetachedSpec writes the spec with 0600.
func WriteDetachedSpec(path string, spec DetachedSpec) error {
	raw, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

// CodeOf maps an execution error onto the wire code the panel stores. Cancelled
// and timed-out runs keep their own codes so the UI does not say "failed" when
// the operator asked for a stop.
func CodeOf(err error) (code, msg string) {
	if err == nil {
		return "", ""
	}
	if errors.Is(err, context.Canceled) {
		return "canceled", "job canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout", "job timed out"
	}
	code, msg = appinstall.CodeOf(err)
	if code == "internal" {
		code = "job_failed"
	}
	if msg == "" {
		msg = err.Error()
	}
	return code, msg
}
