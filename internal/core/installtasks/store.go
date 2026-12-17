// Package installtasks stores the panel installer/upgrader run history.
//
// The shell installer owns the writer on the host (root): it writes one JSON
// document and one line log per run under <data>/state/install-tasks/. The
// panel only reads those files through the API, and the update service drops a
// queued row before writing state/update.request. The schema is deliberately
// flat so both bash and Go can produce the same document without a JSON tool.
package installtasks

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Task kinds and states share the node job vocabulary where possible.
const (
	KindPanelInstall = "panel_install"
	KindPanelUpdate  = "panel_update"

	StatusQueued    = "queued"
	StatusRunning   = "running"
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"
	StatusCanceled  = "canceled"
	StatusTimeout   = "timeout"

	dirName = "install-tasks"
)

var ErrNotFound = errors.New("installtasks: not found")

// Task is one installer/upgrader run shown in the notification & task tray.
type Task struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Target      string `json:"target,omitempty"`
	FromVersion string `json:"from_version,omitempty"`
	NodeID      string `json:"node_id"`
	Status      string `json:"status"`
	Progress    int    `json:"progress"`
	Message     string `json:"message,omitempty"`
	ExitCode    *int   `json:"exit_code,omitempty"`
	Trigger     string `json:"trigger,omitempty"`
	CreatedAt   string `json:"created_at"`
	StartedAt   string `json:"started_at,omitempty"`
	FinishedAt  string `json:"finished_at,omitempty"`
}

// LogLine matches the node job log line shape so the UI renders both alike.
type LogLine struct {
	Seq    int64  `json:"seq"`
	TS     string `json:"ts,omitempty"`
	Level  string `json:"level"`
	Stream string `json:"stream"`
	Line   string `json:"line"`
}

// Logs is the tail of one task log file.
type Logs struct {
	Items     []LogLine `json:"items"`
	FirstSeq  int64     `json:"first_seq"`
	NextSeq   int64     `json:"next_seq"`
	Truncated bool      `json:"truncated"`
}

// Store reads and writes <data>/state/install-tasks.
type Store struct{ root string }

// New points a store at dataDir/state/install-tasks.
func New(dataDir string) *Store {
	return &Store{root: filepath.Join(filepath.Clean(dataDir), "state", dirName)}
}

// Dir is the task directory (exposed for tests and diagnostics).
func (s *Store) Dir() string { return s.root }

// NewID builds a safe sortable id for a new task.
func NewID(prefix string, now time.Time) string {
	var b [3]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s-%s-%s", prefix, now.UTC().Format("20060102T150405Z"), hex.EncodeToString(b[:]))
}

// ValidID accepts the file stem shape used by the shell and the panel.
func ValidID(id string) bool {
	if id == "" || len(id) > 128 || id == "." || id == ".." || strings.Contains(id, "..") {
		return false
	}
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			continue
		}
		return false
	}
	return true
}

// Write stores a task atomically as <id>.json.
func (s *Store) Write(task Task) error {
	if !ValidID(task.ID) {
		return fmt.Errorf("invalid task id %q", task.ID)
	}
	if err := os.MkdirAll(s.root, 0o750); err != nil {
		return err
	}
	body, err := json.MarshalIndent(task, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	path := filepath.Join(s.root, task.ID+".json")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	if _, err := f.Write(body); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Get reads one task; an unknown or malformed id is ErrNotFound.
func (s *Store) Get(id string) (Task, error) {
	if !ValidID(id) {
		return Task{}, ErrNotFound
	}
	raw, err := os.ReadFile(filepath.Join(s.root, id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}
	var task Task
	if err := json.Unmarshal(raw, &task); err != nil {
		return Task{}, fmt.Errorf("parse task %s: %w", id, err)
	}
	return task, nil
}

// List returns tasks newest-first. A missing directory is an empty list.
func (s *Store) List(limit int) ([]Task, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	entries, err := os.ReadDir(s.root)
	if errors.Is(err, os.ErrNotExist) {
		return []Task{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]Task, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".json") || strings.HasPrefix(name, ".") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(s.root, name))
		if err != nil {
			continue
		}
		var task Task
		if err := json.Unmarshal(raw, &task); err != nil || !ValidID(task.ID) {
			continue
		}
		out = append(out, task)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt > out[j].CreatedAt
		}
		return out[i].ID > out[j].ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
