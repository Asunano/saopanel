package cronrepo

// The row shape and the definition rules. Validation here is structural only:
// an empty id cannot be addressed and a bad enum makes the row unreadable to
// the scheduler, but whether "0 3 * * *" is a legal expression is the cron
// package's question (P4c-2), not the storage layer's.

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Backend is who runs the task.
type Backend string

const (
	// BackendInternal runs the task from the agent's own scheduler. It needs
	// nothing from the host, which is the point: a minimal box without cron
	// still works.
	BackendInternal Backend = "internal"
	// BackendSystem hands the task to the host's crond. The agent records it but
	// does not execute it; P4c only promises the internal backend.
	BackendSystem Backend = "system"
)

// Valid reports whether b is a documented backend. The column has no CHECK
// constraint, so this is the only place the closed set is enforced.
func (b Backend) Valid() bool {
	switch b {
	case BackendInternal, BackendSystem:
		return true
	default:
		return false
	}
}

// Overlap decides what a tick does while the previous run is still going.
type Overlap string

const (
	// OverlapSkip drops the tick and records skipped_overlap.
	OverlapSkip Overlap = "skip"
	// OverlapAllow starts anyway, for tasks that are idempotent.
	OverlapAllow Overlap = "allow"
)

// Valid reports whether o is a documented overlap policy.
func (o Overlap) Valid() bool {
	switch o {
	case OverlapSkip, OverlapAllow:
		return true
	default:
		return false
	}
}

// Task types. Only the shell default lives here: the closed set of task types
// is internal/cron's (shell/backup/url/log), and this package stores the name
// verbatim without interpreting the payload.
const (
	// TypeShell is a task whose payload is an argv in Command.
	TypeShell = "shell"
)

// RunAs is who the task runs as. The zero value is the unprivileged service
// user, never root: a root run is a human decision the row has to state.
const (
	RunAsService = "saopanel"
	RunAsRoot    = "root"
)

// DefaultTimeoutSec is what a task without a timeout gets. It is the schema
// default, not a per-type policy: an HTTP check that wants 30s says 30s.
const DefaultTimeoutSec = 300

// Task is one sp_cron_tasks row.
//
// NodeID is deliberately absent: a node database belongs to exactly one agent,
// so the column is repository-owned and a caller cannot choose it.
//
// NextRunAt is the scheduler's fact. Create stores the caller's value; Update
// does not touch it, because editing a definition and recomputing the next fire
// time are two events (the second is SetNext, and it does not bump the version).
//
// LastRunAt/LastStatus/LastJobID/LastBootID are outputs: Create starts them
// empty and only the background setters write them. ResourceVersion is likewise
// repository-owned: Create starts at 1 and every user edit moves it by one.
type Task struct {
	ID      string
	Name    string
	Expr    string
	Command string
	Type    string
	// Params is a JSON object stored verbatim ('{}' for a shell task).
	Params string
	// Backend defaults to internal; Overlap defaults to skip.
	Backend Backend
	Enabled bool
	Overlap Overlap
	CatchUp bool
	// TimeoutSec is the run budget in seconds; 0 is stored as the schema default.
	TimeoutSec int

	NextRunAt  time.Time
	LastRunAt  time.Time
	LastStatus string
	LastJobID  string
	LastBootID string

	RunAs string

	ResourceVersion int
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// taskColumns is the SELECT list of one row. node_id is deliberately absent:
// Task does not expose ownership, so a row can never be handed to a caller as
// if another node's id were an input. scanTask must match this list.
const taskColumns = `id, name, expr, command, type, params, backend, enabled,
	overlap, catch_up, timeout_sec, next_run_at, last_run_at, last_status,
	last_job_id, last_boot_id, run_as, resource_version, created_at, updated_at`

// scanTask reads one row in taskColumns order.
func scanTask(row scanner) (Task, error) {
	var (
		t                Task
		backend, overlap string
		enabled, catchUp int
		next, last       int64
		created, updated int64
	)
	if err := row.Scan(&t.ID, &t.Name, &t.Expr, &t.Command, &t.Type, &t.Params,
		&backend, &enabled, &overlap, &catchUp, &t.TimeoutSec, &next, &last,
		&t.LastStatus, &t.LastJobID, &t.LastBootID, &t.RunAs,
		&t.ResourceVersion, &created, &updated); err != nil {
		return Task{}, err
	}
	t.Backend = Backend(backend)
	t.Overlap = Overlap(overlap)
	t.Enabled = enabled == 1
	t.CatchUp = catchUp == 1
	t.NextRunAt = fromMillis(next)
	t.LastRunAt = fromMillis(last)
	t.CreatedAt = fromMillis(created)
	t.UpdatedAt = fromMillis(updated)
	return t, nil
}

// normalize fills the defaults and rejects a definition this package cannot
// store truthfully. It never reads the clock: callers stamp time separately.
func normalize(t Task) (Task, error) {
	t.ID = strings.TrimSpace(t.ID)
	if err := validID(t.ID); err != nil {
		return Task{}, err
	}
	t.Name = strings.TrimSpace(t.Name)
	t.Expr = strings.TrimSpace(t.Expr)
	if t.Expr == "" {
		return Task{}, fmt.Errorf("cronrepo: task %s: expr is required", t.ID)
	}
	t.Type = strings.TrimSpace(t.Type)
	if t.Type == "" {
		t.Type = TypeShell
	}
	if t.Backend == "" {
		t.Backend = BackendInternal
	}
	if !t.Backend.Valid() {
		return Task{}, fmt.Errorf("cronrepo: task %s: backend %q is not internal or system", t.ID, t.Backend)
	}
	if t.Overlap == "" {
		t.Overlap = OverlapSkip
	}
	if !t.Overlap.Valid() {
		return Task{}, fmt.Errorf("cronrepo: task %s: overlap %q is not skip or allow", t.ID, t.Overlap)
	}
	switch t.RunAs {
	case "":
		t.RunAs = RunAsService
	case RunAsService, RunAsRoot:
	default:
		return Task{}, fmt.Errorf("cronrepo: task %s: run_as %q is not saopanel or root", t.ID, t.RunAs)
	}
	if strings.TrimSpace(t.Params) == "" {
		t.Params = "{}"
	}
	if !json.Valid([]byte(t.Params)) {
		return Task{}, fmt.Errorf("cronrepo: task %s: params is not valid JSON", t.ID)
	}
	if t.TimeoutSec <= 0 {
		t.TimeoutSec = DefaultTimeoutSec
	}
	return t, nil
}

// validID keeps the id addressable and safe to write into an ETag. The id is
// the API path segment and part of the quoted validator, so whitespace, a
// slash or a quote would make the resource impossible to address or match.
func validID(id string) error {
	switch {
	case id == "":
		return fmt.Errorf("cronrepo: task id is required")
	case len(id) > 64:
		return fmt.Errorf("cronrepo: task id %q is longer than 64 bytes", id)
	case strings.ContainsAny(id, " \t\r\n/\\\""):
		return fmt.Errorf("cronrepo: task id %q contains a space, slash or quote", id)
	default:
		return nil
	}
}
