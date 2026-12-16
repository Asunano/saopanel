// Package jobrepo is the agent-side repository for the node job tables
// (migrations/node/0006_jobs.sql): jobs, job_attempts and job_logs.
//
// It is a storage layer and nothing else:
//
//   - A job row is both queue and history. Create writes a row, ClaimNext takes
//     the next queued one in priority order inside a transaction, and Finish
//     records a terminal state. The dispatcher and the executor live above this
//     package.
//   - node_id is the id the Repo was built with. A node database belongs to
//     exactly one agent, so the column is overwritten on write rather than
//     trusted (agent-data-ownership §2.8).
//   - Logs are a ring: seq is per job and monotonic, the append path deletes
//     the oldest rows past 2000 lines or 1 MiB, and the counters on the job row
//     say where the retained window starts. A reader asking for after_seq=0
//     after a trim is not told the log begins at line one.
//   - Retain deletes old terminal jobs together with their attempts and logs.
//     The schema deliberately has no foreign keys, so the cascade is done
//     explicitly in one transaction.
//
// The panel's internal/jobs store is the behavioural reference, but not a
// dependency: it is bound to the panel schema (node, log_path, scope, pid) and
// to its writer queue. P4 keeps the node write path separate.
package jobrepo

import "time"

// Status is the job state machine. The strings are the API and audit names.
type Status string

const (
	// StatusQueued is a row waiting for ClaimNext.
	StatusQueued Status = "queued"
	// StatusRunning is a row claimed by an executor.
	StatusRunning Status = "running"
	// StatusInterrupted is a row that was running when the agent restarted.
	// It is terminal: the process is gone and nothing will finish it.
	StatusInterrupted Status = "interrupted"
	StatusSucceeded   Status = "succeeded"
	StatusFailed      Status = "failed"
	StatusCanceled    Status = "canceled"
	StatusTimeout     Status = "timeout"
)

// Terminal reports whether no further transition is possible without a retry.
func (s Status) Terminal() bool {
	switch s {
	case StatusInterrupted, StatusSucceeded, StatusFailed, StatusCanceled, StatusTimeout:
		return true
	default:
		return false
	}
}

// Valid reports whether s is a documented state.
func (s Status) Valid() bool {
	switch s {
	case StatusQueued, StatusRunning, StatusInterrupted,
		StatusSucceeded, StatusFailed, StatusCanceled, StatusTimeout:
		return true
	default:
		return false
	}
}

// Job is one jobs row. Timestamps are UTC and zero means "not set"; a queued
// job has a zero StartedAt and a running job a zero FinishedAt.
//
// ExitCode is a pointer because "exited with 0" and "never exited" are
// different facts. SpecJSON and ResultJSON are stored verbatim: this package
// does not interpret a kind's spec.
type Job struct {
	ID              string
	NodeID          string
	Kind            string
	Target          string
	Dest            string
	Status          Status
	Priority        int
	IdempotencyKey  string
	Attempt         int
	Progress        int
	Message         string
	ExitCode        *int
	CancelRequested bool
	SpecJSON        string
	ResultJSON      string
	RuntimeMax      int // seconds, the API's runtime_max_sec
	LogBytes        int64
	LogTruncated    bool
	FirstSeq        int64
	CreatedAt       time.Time
	StartedAt       time.Time
	FinishedAt      time.Time
}

// LogLine is one job_logs row.
type LogLine struct {
	Seq    int64
	TS     time.Time
	Level  string
	Stream string
	Line   string
}
