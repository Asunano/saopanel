package agentapi

import (
	"encoding/json"
	"time"
)

// DomainCron is the scheduled-task domain in Capabilities.Domains. It lives
// with the cron DTOs because the domain lands together with its endpoints.
const DomainCron = "cron"

// CronTask is one sp_cron_tasks row as the agent serves it: the payload of
// GET /v1/cron/tasks/{id}, one item of GET /v1/cron/tasks, and the body of the
// create and update writes.
//
// Version is the concurrency counter (the resource_version column) and is the
// number in ETag; ExpectedVersion is request-only and lets a PUT name the
// version it read without an If-Match header. A response never carries it.
//
// Params is the typed payload object (protocol.CronTask) stored verbatim, '{}'
// for a shell task. Command is a shell task's argv line, exactly as the row
// stores it; the other three types leave it empty.
type CronTask struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	Expr       string          `json:"expr"`
	Command    string          `json:"command"`
	Backend    string          `json:"backend"`
	Overlap    string          `json:"overlap"`
	TimeoutSec int             `json:"timeout_sec"`
	Enabled    bool            `json:"enabled"`
	Type       string          `json:"type"`
	Params     json.RawMessage `json:"params"`
	CatchUp    bool            `json:"catch_up"`
	RunAs      string          `json:"run_as"`
	// Confirm is not persisted: a root task must repeat its name here (create/
	// update) or in ?confirm= (run), so the approval token alone cannot start
	// an arbitrary root command.
	Confirm string `json:"confirm,omitempty"`

	NextRunAt  *time.Time `json:"next_run_at,omitempty"`
	LastRunAt  *time.Time `json:"last_run_at,omitempty"`
	LastStatus string     `json:"last_status"`
	LastJobID  string     `json:"last_job_id"`

	Version   int       `json:"version"`
	ETag      string    `json:"etag"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	// ExpectedVersion is the PUT precondition alternative to If-Match.
	ExpectedVersion *int `json:"expected_version,omitempty"`
}

// CronTaskList is the payload of GET /v1/cron/tasks. Items is always an array,
// never null; the task set is small enough to read whole, so there is no
// cursor.
type CronTaskList struct {
	Items []CronTask `json:"items"`
}

// CronRun is one manual or scheduled run as the node job store records it:
// a cron_run job whose target is the task id.
type CronRun struct {
	JobID      string     `json:"job_id"`
	TaskID     string     `json:"task_id"`
	Status     string     `json:"status"`
	Message    string     `json:"message,omitempty"`
	ExitCode   *int       `json:"exit_code,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// CronRunList is the payload of GET /v1/cron/runs. Items is always an array,
// never null.
type CronRunList struct {
	Items []CronRun `json:"items"`
}

// CronRunAccepted is the 202 payload of POST /v1/cron/tasks/{id}/run: the node
// job that will perform the run. The client follows Location (/v1/jobs/{id}).
type CronRunAccepted struct {
	JobID string `json:"job_id"`
}
