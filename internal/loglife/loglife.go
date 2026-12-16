// Package loglife rotates and compresses the panel's own log files and the
// site log directory.
//
// It is deliberately independent of systemd and of the host's logrotate: a
// container has neither, and a panel on a 1G box should not depend on a
// distribution's timer. The installer still writes /etc/logrotate.d/saopanel as
// a system fallback; this loop is what runs in a container or when the
// logrotate package is absent.
package loglife

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"saopanel/internal/config"
	"saopanel/internal/core/rt"
)

// Schedule clock: the daily run happens at 03:20 local time. It is after the
// 03:10 database backup so the two never compete for disk I/O.
const dailyHour, dailyMinute = 3, 20

// ErrBusy is returned when a manual run overlaps the scheduled one.
var ErrBusy = errors.New("log lifecycle is already running")

// DirReport is one directory's slice of a run.
type DirReport struct {
	Dir        string   `json:"dir"`
	Scanned    int      `json:"scanned"`
	Rotated    []string `json:"rotated,omitempty"`
	Compressed int      `json:"compressed"`
	Deleted    []string `json:"deleted,omitempty"`
	Errors     []string `json:"errors,omitempty"`
	Bytes      int64    `json:"bytes"`
}

// Report is the result of one run.
type Report struct {
	StartedAt  time.Time   `json:"started_at"`
	FinishedAt time.Time   `json:"finished_at"`
	Disabled   bool        `json:"disabled,omitempty"`
	Dirs       []DirReport `json:"dirs"`
	Rotated    int         `json:"rotated"`
	Compressed int         `json:"compressed"`
	Deleted    int         `json:"deleted"`
	Errors     int         `json:"errors"`
}

// DirStat is the read-only view of one configured directory.
type DirStat struct {
	Dir      string `json:"dir"`
	Exists   bool   `json:"exists"`
	Files    int    `json:"files"`
	Bytes    int64  `json:"bytes"`
	Archives int    `json:"archives"`
}

// Status is what the agent's GET /v1/logs/lifecycle returns.
type Status struct {
	Policy     config.LogLifecycleSettings `json:"policy"`
	LastRun    *time.Time                  `json:"last_run,omitempty"`
	LastError  string                      `json:"last_error,omitempty"`
	NextRun    time.Time                   `json:"next_run"`
	Running    bool                        `json:"running"`
	Dirs       []DirStat                   `json:"dirs"`
	LastReport *Report                     `json:"last_report,omitempty"`
}

// Options wires a manager. AllowedRoots is a hard boundary from the layout;
// a policy may only name a directory below one of them.
type Options struct {
	Policy       config.LogLifecycleSettings
	AllowedRoots []string
	ConfigPath   string
	Logger       *slog.Logger
	Now          func() time.Time
}

// Manager owns the policy and the single run lock.
type Manager struct {
	mu         sync.Mutex
	policy     config.LogLifecycleSettings
	allowed    []string
	configPath string
	log        *slog.Logger
	now        func() time.Time

	running    bool
	lastRun    time.Time
	lastError  string
	lastReport *Report
}

// New validates the initial policy and returns a manager. It does not start
// the scheduler; the caller does that once the HTTP server is ready.
func New(o Options) (*Manager, error) {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	policy, err := config.NormalizeLogLifecycle(o.Policy, o.AllowedRoots)
	if err != nil {
		return nil, err
	}
	return &Manager{
		policy:     policy,
		allowed:    append([]string{}, o.AllowedRoots...),
		configPath: o.ConfigPath,
		log:        o.Logger,
		now:        o.Now,
	}, nil
}

// Policy returns a copy of the active policy.
func (m *Manager) Policy() config.LogLifecycleSettings {
	m.mu.Lock()
	defer m.mu.Unlock()
	return clonePolicy(m.policy)
}

func clonePolicy(p config.LogLifecycleSettings) config.LogLifecycleSettings {
	p.Dirs = append([]string{}, p.Dirs...)
	return p
}

// Update validates, persists and applies a policy. Rotation is in-process, so
// the new values are effective for the next run without a restart.
func (m *Manager) Update(in config.LogLifecycleSettings) error {
	next, err := config.NormalizeLogLifecycle(in, m.allowed)
	if err != nil {
		return err
	}
	if m.configPath != "" {
		if err := config.SaveLogLifecycle(m.configPath, next); err != nil {
			return fmt.Errorf("save panel.yaml: %w", err)
		}
	}
	m.mu.Lock()
	m.policy = next
	m.lastError = ""
	m.mu.Unlock()
	return nil
}

// Status renders the current policy and the last run, with a fresh directory
// scan. The scan is bounded to the configured roots and never follows links.
func (m *Manager) Status() Status {
	m.mu.Lock()
	policy := clonePolicy(m.policy)
	lastRun := m.lastRun
	lastError := m.lastError
	running := m.running
	report := m.lastReport
	m.mu.Unlock()

	st := Status{
		Policy:    policy,
		LastError: lastError,
		NextRun:   nextRun(policy, m.now()),
		Running:   running,
	}
	if !lastRun.IsZero() {
		t := lastRun
		st.LastRun = &t
	}
	if report != nil {
		cp := *report
		st.LastReport = &cp
	}
	for _, dir := range policy.Dirs {
		st.Dirs = append(st.Dirs, statDir(dir))
	}
	return st
}

// Start launches the scheduler. It checks once a minute so a laptop resuming
// from sleep, or an operator changing the schedule, does not need a restart.
func (m *Manager) Start(ctx context.Context) {
	rt.Go("loglife.schedule", func(context.Context) { m.loop(ctx) })
}

func (m *Manager) loop(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if m.due(m.now()) {
				if _, err := m.Run(ctx); err != nil && !errors.Is(err, ErrBusy) {
					m.log.Warn("log lifecycle run failed", "err", err)
				}
			}
		}
	}
}

// due reports whether the policy's schedule has come around since the last run.
func (m *Manager) due(now time.Time) bool {
	m.mu.Lock()
	enabled := m.policy.Enabled
	schedule := m.policy.Schedule
	last := m.lastRun
	m.mu.Unlock()
	if !enabled {
		return false
	}
	if last.IsZero() {
		return schedule == "hourly" || now.Hour() > dailyHour ||
			(now.Hour() == dailyHour && now.Minute() >= dailyMinute)
	}
	switch schedule {
	case "hourly":
		return now.Sub(last) >= time.Hour
	default:
		at := time.Date(now.Year(), now.Month(), now.Day(), dailyHour, dailyMinute, 0, 0, now.Location())
		y, mo, d := last.Date()
		ny, nmo, nd := now.Date()
		return last.Before(now) && (y != ny || mo != nmo || d != nd) && !now.Before(at)
	}
}

func nextRun(p config.LogLifecycleSettings, now time.Time) time.Time {
	if !p.Enabled {
		return time.Time{}
	}
	if p.Schedule == "hourly" {
		return now.Truncate(time.Hour).Add(time.Hour)
	}
	next := time.Date(now.Year(), now.Month(), now.Day(), dailyHour, dailyMinute, 0, 0, now.Location())
	if !next.After(now) {
		next = next.Add(24 * time.Hour)
	}
	return next
}

func statDir(dir string) DirStat {
	out := DirStat{Dir: dir}
	if _, err := os.Stat(dir); err != nil {
		return out
	}
	out.Exists = true
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if info, err := d.Info(); err == nil {
			out.Files++
			out.Bytes += info.Size()
		}
		if isArchiveName(d.Name()) {
			out.Archives++
		}
		return nil
	})
	return out
}
