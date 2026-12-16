// Package jobs holds the job vocabulary shared by the agent-side execution
// bodies and the detached runner.
//
// The panel no longer owns a job queue (P7-4), and P7-5 deleted the old
// panel-side cron scheduler. What remains here is the set of types and the
// detached-runner helpers the agent imports: Status/Kind are the names a job
// row and a scope child agree on, and Spec/Job are the read model the protocol
// and the job bodies still use.
package jobs

import (
	"time"

	"saopanel/pkg/protocol"
)

// Status is the job state machine from 01 §2.8.
type Status string

const (
	StatusQueued    Status = "queued"
	StatusStarting  Status = "starting"
	StatusRunning   Status = "running"
	StatusSucceeded Status = "succeeded"
	StatusFailed    Status = "failed"
	StatusCanceled  Status = "canceled"
	StatusTimeout   Status = "timeout"
)

// Kind is what the job does.
type Kind string

const (
	KindBackup Kind = "backup"
	KindScan   Kind = "scan"
	KindProbe  Kind = "probe"
	// KindAppInstall installs one application from the store.
	KindAppInstall Kind = "app_install"
	// The other three verbs touch systemd too, so they take the same path.
	KindAppUninstall Kind = "app_uninstall"
	KindAppStart     Kind = "app_start"
	KindAppStop      Kind = "app_stop"
	// KindAppReload re-reads the unit's configuration.
	KindAppReload Kind = "app_reload"
	// KindCronRun is one scheduled task run. The command is an argv split at
	// submit time, never a shell string.
	KindCronRun Kind = "cron_run"
	// Site backup work is split into three verbs so the child never guesses
	// from a flag: create the archive, stage an archive for restore, or stage
	// it for a clone.
	KindSiteBackup  Kind = "site_backup"
	KindSiteRestore Kind = "site_restore"
	KindSiteClone   Kind = "site_clone"
	// Database dump/import run as child processes too.
	KindDatabaseDump   Kind = "database_dump"
	KindDatabaseImport Kind = "database_import"
)

// The users a cron run may name. The strings are the same as the cron store's,
// repeated here because jobs must not import the module layer backwards.
const (
	RunAsService = "saopanel"
	RunAsRoot    = "root"
)

// Priority orders work that used to share one queue: a click beats a schedule
// beats an automatic snapshot.
type Priority int

const (
	PriorityAuto     Priority = 0
	PrioritySchedule Priority = 1
	PriorityManual   Priority = 2
)

// Terminal reports whether no further transition is possible without a retry.
func (s Status) Terminal() bool {
	switch s {
	case StatusSucceeded, StatusFailed, StatusCanceled, StatusTimeout:
		return true
	default:
		return false
	}
}

// Valid reports whether s is a documented state.
func (s Status) Valid() bool {
	switch s {
	case StatusQueued, StatusStarting, StatusRunning,
		StatusSucceeded, StatusFailed, StatusCanceled, StatusTimeout:
		return true
	default:
		return false
	}
}

// Spec is the per-kind payload carried from a caller to the execution body.
// The wire shape is kept because pkg/protocol and the detached runner still
// build it.
type Spec struct {
	Kind           Kind     `json:"kind"`
	Target         string   `json:"target"`
	Dest           string   `json:"dest,omitempty"`
	Node           string   `json:"node,omitempty"`
	Priority       Priority `json:"priority,omitempty"`
	IdempotencyKey string   `json:"idempotency_key,omitempty"`
	RuntimeMaxSec  int      `json:"runtime_max_sec,omitempty"`
	// ProbeSec is only used by KindProbe.
	ProbeSec int `json:"probe_sec,omitempty"`
	// Command is the argv of a cron run, already split. It is not a shell line:
	// the scheduler never builds one, so a task cannot escape its own arguments.
	Command []string `json:"command,omitempty"`
	// RunAs is the user a cron run executes as. Empty means the executor's own
	// identity (app work and backups); a cron task always names one.
	RunAs string `json:"run_as,omitempty"`
	// The app_install kind needs the panel's paths; they come from the
	// composition root, never from the request.
	AppsRoot    string `json:"apps_root,omitempty"`
	UnitDir     string `json:"unit_dir,omitempty"`
	ManifestDir string `json:"manifest_dir,omitempty"`
	// Backup is the site backup spec.
	Backup *protocol.BackupRun `json:"backup,omitempty"`
	// Database is the database dump/import spec. It carries paths and
	// connection metadata, never a password.
	Database *protocol.DatabaseRun `json:"database,omitempty"`
	// Cron is the non-shell scheduled-task payload.
	Cron *protocol.CronTask `json:"cron,omitempty"`
}

// Job is one row, with the attempt number that produced it.
type Job struct {
	ID             string   `json:"id"`
	Kind           Kind     `json:"kind"`
	Target         string   `json:"target"`
	Dest           string   `json:"dest,omitempty"`
	Node           string   `json:"node"`
	Status         Status   `json:"status"`
	Priority       Priority `json:"priority"`
	IdempotencyKey string   `json:"idempotency_key,omitempty"`
	Attempt        int      `json:"attempt"`
	Isolation      string   `json:"isolation,omitempty"`
	Progress       int      `json:"progress"`
	Message        string   `json:"message,omitempty"`
	ExitCode       *int     `json:"exit_code,omitempty"`
	LogPath        string   `json:"log_path,omitempty"`
	Scope          string   `json:"scope,omitempty"`
	PID            int      `json:"pid,omitempty"`
	RuntimeMaxSec  int      `json:"runtime_max_sec,omitempty"`
	ProbeSec       int      `json:"probe_sec,omitempty"`
	// Command is a cron_run's argv, stored with the row: the child reads the row,
	// not the submission, and a retry has nothing else to go on.
	Command []string `json:"command,omitempty"`
	RunAs   string   `json:"run_as,omitempty"`
	// SpecJSON is the persisted per-kind payload. It is deliberately not part
	// of the job JSON the API returns.
	SpecJSON        string    `json:"-"`
	CancelRequested bool      `json:"cancel_requested"`
	CreatedAt       time.Time `json:"created_at"`
	StartedAt       time.Time `json:"started_at,omitempty"`
	FinishedAt      time.Time `json:"finished_at,omitempty"`
}
