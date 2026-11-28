// Package jobs is the durable job runtime: state machine, queue, idempotency,
// cancellation and log rotation (01 §2.8).
//
// A job row is the queue. The service claims queued rows under a mutex, starts
// at most four processes and always one backup or scan per node, and lets a
// short-lived child do the work. The child writes progress straight to SQLite;
// the parent only reads it back, so a 100MB backup never enters the panel heap.
package jobs

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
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

// Kind is what the job does. Probe is a self-test kind used to exercise the
// runner (cancel, kill, idempotency) without touching user data.
type Kind string

const (
	KindBackup Kind = "backup"
	KindScan   Kind = "scan"
	KindProbe  Kind = "probe"
	// KindAppInstall installs one application from the store. It runs as a child
	// like a backup: an install writes files and talks to systemd, and it must
	// die alone if it is cancelled.
	KindAppInstall Kind = "app_install"
	// The other three verbs touch systemd too, so they take the same path.
	KindAppUninstall Kind = "app_uninstall"
	KindAppStart     Kind = "app_start"
	KindAppStop      Kind = "app_stop"
	// KindAppReload re-reads the unit's configuration. It is a job for the same
	// reason start and stop are: on a host the panel is not root and only the
	// agent may ask systemd for anything.
	KindAppReload Kind = "app_reload"
	// KindCronRun is one scheduled task run. The command is an argv split at submit
	// time, never a shell string: no pipes, no globbing, no variable expansion,
	// which is also what makes it safe to hand to a child.
	KindCronRun Kind = "cron_run"
	// Site backup work is split into three verbs so the child never guesses
	// from a flag: create the archive, stage an archive for restore, or stage
	// it for a clone. The panel applies the site configuration itself; a backup
	// archive is never a shortcut around the six-step change.
	KindSiteBackup  Kind = "site_backup"
	KindSiteRestore Kind = "site_restore"
	KindSiteClone   Kind = "site_clone"
	// Database dump/import run as child processes too. They use the source's
	// separate admin credential and never hold the read-only query path open.
	KindDatabaseDump   Kind = "database_dump"
	KindDatabaseImport Kind = "database_import"
)

// The users a cron run may name. The strings are the same as the cron store's,
// repeated here because jobs must not import the module layer backwards.
const (
	RunAsService = "saopanel"
	RunAsRoot    = "root"
)

// Priority orders the queue: a click beats a schedule beats an automatic
// snapshot.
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

// Spec is a submission. Durations cross the API as seconds so the JSON stays
// boring.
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
	// Backup is the site backup spec. It is persisted in spec_json so a retry
	// and a restart see the same paths and configuration bytes.
	Backup *protocol.BackupRun `json:"backup,omitempty"`
	// Database is the database dump/import spec. It carries paths and
	// connection metadata, never a password.
	Database *protocol.DatabaseRun `json:"database,omitempty"`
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
	// of the job JSON the API returns: it can carry a whole site snapshot and
	// configuration bytes, and the jobs list has no business serving that.
	SpecJSON        string    `json:"-"`
	CancelRequested bool      `json:"cancel_requested"`
	CreatedAt       time.Time `json:"created_at"`
	StartedAt       time.Time `json:"started_at,omitempty"`
	FinishedAt      time.Time `json:"finished_at,omitempty"`
}

// Errors the transport maps to 4xx instead of 500.
var (
	ErrNotFound      = errors.New("job not found")
	ErrNotCancelable = errors.New("job is already finished")
	ErrNotRetryable  = errors.New("only a failed, canceled or timed-out job can be retried")
	ErrBadSpec       = errors.New("invalid job spec")
)

// Validate checks the fields every kind shares plus the per-kind requirements.
func (s *Spec) Validate() error {
	app := appKind(s.Kind)
	siteBackup := s.Kind == KindSiteBackup || s.Kind == KindSiteRestore || s.Kind == KindSiteClone
	if !app && !siteBackup && s.Kind != KindBackup && s.Kind != KindScan && s.Kind != KindProbe && s.Kind != KindCronRun &&
		s.Kind != KindDatabaseDump && s.Kind != KindDatabaseImport {
		return fmt.Errorf("%w: unknown kind %q", ErrBadSpec, s.Kind)
	}
	if s.Node == "" {
		s.Node = "local"
	}
	if s.Priority < PriorityAuto || s.Priority > PriorityManual {
		return fmt.Errorf("%w: priority must be 0, 1 or 2", ErrBadSpec)
	}
	if len(s.IdempotencyKey) > 128 {
		return fmt.Errorf("%w: idempotency_key is longer than 128 bytes", ErrBadSpec)
	}
	if s.Kind == KindBackup || s.Kind == KindScan {
		if err := absolute("target", s.Target); err != nil {
			return err
		}
	}
	if s.Kind == KindBackup {
		if err := absolute("dest", s.Dest); err != nil {
			return err
		}
	}
	if app {
		if err := validateAppSpec(s); err != nil {
			return err
		}
	}
	if siteBackup {
		if err := validateBackup(s.Kind, s.Backup); err != nil {
			return err
		}
	}
	if s.Kind == KindDatabaseDump || s.Kind == KindDatabaseImport {
		if err := validateDatabaseRun(s.Kind, s.Database); err != nil {
			return err
		}
	}
	if s.Kind == KindCronRun {
		if err := validateCronSpec(s); err != nil {
			return err
		}
	} else if s.RunAs != "" {
		return fmt.Errorf("%w: only a cron_run names run_as", ErrBadSpec)
	}
	if s.ProbeSec < 0 || s.ProbeSec > 3600 {
		return fmt.Errorf("%w: probe_sec must be 0..3600", ErrBadSpec)
	}
	return nil
}

func validateDatabaseRun(kind Kind, d *protocol.DatabaseRun) error {
	if d == nil {
		return fmt.Errorf("%w: %s needs a database payload", ErrBadSpec, kind)
	}
	if d.SourceID == "" || d.Engine == "" || d.Operation == "" {
		return fmt.Errorf("%w: database source, engine and operation are required", ErrBadSpec)
	}
	if strings.ContainsAny(d.SourceID, "/\\\x00\r\n") {
		return fmt.Errorf("%w: database source id is not a slug", ErrBadSpec)
	}
	if err := absolute("archive", d.Archive); err != nil {
		return err
	}
	if d.Staging != "" {
		if err := absolute("staging", d.Staging); err != nil {
			return err
		}
	}
	if d.Secret != "" {
		if err := absolute("secret", d.Secret); err != nil {
			return err
		}
	}
	if d.Engine == "sqlite" {
		if err := absolute("sqlite", d.SQLite); err != nil {
			return err
		}
	} else if d.Database == "" || d.User == "" {
		return fmt.Errorf("%w: remote database needs database and user", ErrBadSpec)
	}
	if d.Keep < 0 {
		return fmt.Errorf("%w: keep must not be negative", ErrBadSpec)
	}
	return nil
}

func validateAppSpec(s *Spec) error {
	if s.Target == "" || strings.ContainsAny(s.Target, "/\\") {
		return fmt.Errorf("%w: an app job target must be an app id", ErrBadSpec)
	}
	if s.AppsRoot == "" || s.UnitDir == "" || s.ManifestDir == "" {
		return fmt.Errorf("%w: app_install needs apps_root, unit_dir and manifest_dir", ErrBadSpec)
	}
	return nil
}

func validateCronSpec(s *Spec) error {
	if len(s.Command) == 0 {
		return fmt.Errorf("%w: cron_run needs a command", ErrBadSpec)
	}
	if len(s.Command) > 32 {
		return fmt.Errorf("%w: cron_run takes at most 32 arguments", ErrBadSpec)
	}
	for _, a := range s.Command {
		if len(a) > 1024 || strings.ContainsRune(a, 0) {
			return fmt.Errorf("%w: an argument is too long or has a NUL", ErrBadSpec)
		}
	}
	switch s.RunAs {
	case "", RunAsService, RunAsRoot:
	default:
		return fmt.Errorf("%w: run_as must be saopanel or root", ErrBadSpec)
	}
	return nil
}

func validateBackup(kind Kind, b *protocol.BackupRun) error {
	if b == nil {
		return fmt.Errorf("%w: %s needs a backup payload", ErrBadSpec, kind)
	}
	if b.ID == "" || b.SiteID == "" {
		return fmt.Errorf("%w: backup id and site id are required", ErrBadSpec)
	}
	if kind == KindSiteBackup {
		if b.SiteJSON == "" || b.Root == "" {
			return fmt.Errorf("%w: site backup needs site_json and root", ErrBadSpec)
		}
	} else if b.Archive == "" || b.Staging == "" {
		return fmt.Errorf("%w: %s needs archive and staging", ErrBadSpec, kind)
	}
	for field, path := range map[string]string{
		"archive": b.Archive, "root": b.Root, "staging": b.Staging,
	} {
		if path == "" {
			continue
		}
		if err := absolute(field, path); err != nil {
			return err
		}
	}
	return nil
}

func absolute(field, path string) error {
	if path == "" {
		return fmt.Errorf("%w: %s is required", ErrBadSpec, field)
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("%w: %s must be absolute", ErrBadSpec, field)
	}
	if strings.Contains(path, "..") {
		return fmt.Errorf("%w: %s must not contain ..", ErrBadSpec, field)
	}
	return nil
}

// NewID returns a time-sortable-enough random id. No dependency, no sequence
// that leaks how many jobs the panel has run.
func NewID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("j%d", time.Now().UnixNano())
	}
	return "j" + hex.EncodeToString(b[:])
}
