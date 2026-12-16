// Package skills turns the five assistant scenarios into configuration.
//
// A skill is not code: it contributes a prompt fragment, a tool whitelist, a
// checklist and an output template. The loop asks this package which tools are
// visible, so disabling "deploy" removes only the tools no enabled scenario
// offers. Tools mentioned by no scenario stay available as general operations.
package skills

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	aitools "saopanel/internal/ai/tools"
)

// Skill is one scenario definition plus its operator switch and the runtime
// state the skills page shows (P9-6 §3.7.4: "最近调用/失败").
type Skill struct {
	ID             string   `json:"id"`
	Title          string   `json:"title"`
	Description    string   `json:"description"`
	Enabled        bool     `json:"enabled"`
	SystemPrompt   string   `json:"system_prompt"`
	Tools          []string `json:"tools"`
	Checklist      []string `json:"checklist"`
	OutputTemplate string   `json:"output_template"`
	// Runtime counters. They never decide what a skill may do; they only tell
	// the operator whether its tools have been used and what failed last.
	CallCount     int64  `json:"call_count"`
	FailureCount  int64  `json:"failure_count"`
	LastCallAt    int64  `json:"last_call_at"`
	LastOKAt      int64  `json:"last_ok_at"`
	LastFailureAt int64  `json:"last_failure_at"`
	LastError     string `json:"last_error"`
}

// Execer is the panel's single-write queue.
type Execer interface {
	Exec(ctx context.Context, query string, args ...any) error
}

// Store merges the code-defined definitions with sp_ai_skills.
type Store struct {
	db  *sql.DB
	w   Execer
	now func() time.Time
}

// New builds the store. A nil db returns built-in defaults only; this is what
// keeps module-list and tests independent from a database.
func New(db *sql.DB, w Execer, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, w: w, now: now}
}

// Update is one PUT row.
type Update struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

// List returns every defined skill in stable order with the stored switches
// and the runtime counters applied. Missing rows keep the code defaults: the
// definitions, not the database, decide what a fresh install offers.
func (s *Store) List(ctx context.Context) ([]Skill, error) {
	out := Definitions()
	if s.db == nil {
		return out, nil
	}
	switches, err := s.enabledSwitches(ctx)
	if err != nil {
		return nil, err
	}
	stats, err := s.runtimeStats(ctx)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if enabled, ok := switches[out[i].ID]; ok {
			out[i].Enabled = enabled
		}
		if st, ok := stats[out[i].ID]; ok {
			out[i].CallCount = st.call
			out[i].FailureCount = st.failure
			out[i].LastCallAt = st.lastCall
			out[i].LastOKAt = st.lastOK
			out[i].LastFailureAt = st.lastFailure
			out[i].LastError = st.lastError
		}
	}
	return out, nil
}

// enabledSwitches reads the operator's saved switches.
func (s *Store) enabledSwitches(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,enabled FROM sp_ai_skills`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		var enabled int
		if err := rows.Scan(&id, &enabled); err != nil {
			return nil, err
		}
		out[id] = enabled != 0
	}
	return out, rows.Err()
}

// runtimeStats reads the telemetry table. It is separate from the switches so
// this query never blocks an operator save and can be missing on an older DB.
func (s *Store) runtimeStats(ctx context.Context) (map[string]skillStats, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,call_count,failure_count,
		last_call_at,last_ok_at,last_failure_at,last_error FROM sp_ai_skill_stats`)
	if err != nil {
		// A database that has not run migration 0049 yet has no stats table; an
		// upgrade must not make the skills page unreadable.
		return map[string]skillStats{}, nil
	}
	defer rows.Close()
	out := map[string]skillStats{}
	for rows.Next() {
		var id string
		var st skillStats
		if err := rows.Scan(&id, &st.call, &st.failure, &st.lastCall,
			&st.lastOK, &st.lastFailure, &st.lastError); err != nil {
			return nil, err
		}
		out[id] = st
	}
	return out, rows.Err()
}

// skillStats is the runtime half of one skill row.
type skillStats struct {
	call, failure, lastCall, lastOK, lastFailure int64
	lastError                                    string
}

// Set applies enabled switches. It validates every id before writing any row,
// so a typo cannot leave half a configuration committed.
func (s *Store) Set(ctx context.Context, updates []Update) ([]Skill, error) {
	if s.w == nil {
		return nil, errors.New("ai skills: write store unavailable")
	}
	defined := map[string]bool{}
	for _, d := range Definitions() {
		defined[d.ID] = true
	}
	if len(updates) == 0 {
		return nil, errors.New("ai skills: at least one skill is required")
	}
	now := s.now().UTC().UnixMilli()
	for _, u := range updates {
		if !defined[strings.TrimSpace(u.ID)] {
			return nil, fmt.Errorf("ai skills: unknown skill %q", u.ID)
		}
	}
	for _, u := range updates {
		enabled := 0
		if u.Enabled {
			enabled = 1
		}
		if err := s.w.Exec(ctx, `INSERT INTO sp_ai_skills (id,enabled,updated_at)
			VALUES (?,?,?) ON CONFLICT(id) DO UPDATE SET
			enabled=excluded.enabled, updated_at=excluded.updated_at`,
			strings.TrimSpace(u.ID), enabled, now); err != nil {
			return nil, err
		}
	}
	return s.List(ctx)
}

// EnabledMap is what the tool filter needs. An error means the caller should
// fail open: a database hiccup must not silently remove capabilities.
func (s *Store) EnabledMap(ctx context.Context) (map[string]bool, error) {
	list, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(list))
	for _, skill := range list {
		out[skill.ID] = skill.Enabled
	}
	return out, nil
}

// RecordTool records one executable tool outcome against its skill. It is
// best-effort telemetry for the skills page: a metrics write must never fail or
// delay the operation it measures.
func (s *Store) RecordTool(ctx context.Context, skill, tool string, ok bool, errMsg string) {
	if s == nil || s.w == nil {
		return
	}
	id := strings.TrimSpace(skill)
	if id == "" {
		return
	}
	now := s.now().UTC().UnixMilli()
	if ok {
		_ = s.w.Exec(ctx, `INSERT INTO sp_ai_skill_stats
			(id,call_count,failure_count,last_call_at,last_ok_at,last_failure_at,last_error,updated_at)
			VALUES (?,1,0,?,?,0,'',?)
			ON CONFLICT(id) DO UPDATE SET call_count=call_count+1,
			last_call_at=excluded.last_call_at, last_ok_at=excluded.last_ok_at,
			updated_at=excluded.updated_at`,
			id, now, now, now)
		return
	}
	_ = s.w.Exec(ctx, `INSERT INTO sp_ai_skill_stats
		(id,call_count,failure_count,last_call_at,last_ok_at,last_failure_at,last_error,updated_at)
		VALUES (?,1,1,?,0,?,'',?)
		ON CONFLICT(id) DO UPDATE SET call_count=call_count+1, failure_count=failure_count+1,
		last_call_at=excluded.last_call_at, last_failure_at=excluded.last_failure_at,
		last_error=excluded.last_error, updated_at=excluded.updated_at`,
		id, now, now, now)
	if msg := truncateErr(errMsg); msg != "" {
		_ = s.w.Exec(ctx, `UPDATE sp_ai_skill_stats SET last_error=? WHERE id=?`, msg, id)
	}
}

// truncateErr bounds the stored failure text: it is a hint, not a log.
func truncateErr(msg string) string {
	msg = strings.TrimSpace(msg)
	if len(msg) > 500 {
		return msg[:500] + "…"
	}
	return msg
}

// Filter hides tools that belong exclusively to disabled scenarios.
//
// "Belongs" is a glob match against a scenario's whitelist. A tool covered by
// an enabled scenario, or by no scenario at all, remains visible. Memory tools
// are always available because they are the recovery path when a long task is
// interrupted.
func Filter(list []aitools.Tool, enabled map[string]bool) []aitools.Tool {
	if enabled == nil {
		return list
	}
	defs := Definitions()
	owned := func(name string) (all []string, active bool) {
		for _, d := range defs {
			if !matchesAny(name, d.Tools) {
				continue
			}
			all = append(all, d.ID)
			if enabled[d.ID] {
				active = true
			}
		}
		return all, active
	}
	out := make([]aitools.Tool, 0, len(list))
	for _, t := range list {
		if alwaysVisible(t.Name) {
			out = append(out, t)
			continue
		}
		all, active := owned(t.Name)
		if len(all) == 0 || active {
			out = append(out, t)
		}
	}
	return out
}

// PromptHints renders the enabled scenarios into the system prompt. The limit
// is intentional: a skill is a focused checklist, not a second manual.
func PromptHints(list []Skill) string {
	var b strings.Builder
	for _, s := range list {
		if !s.Enabled {
			continue
		}
		b.WriteString("\n[技能] " + s.Title + "：" + s.SystemPrompt + "\n")
		if len(s.Checklist) > 0 {
			b.WriteString("检查清单：" + strings.Join(s.Checklist, "；") + "\n")
		}
		if s.OutputTemplate != "" {
			b.WriteString("输出格式：" + s.OutputTemplate + "\n")
		}
	}
	return b.String()
}

func alwaysVisible(name string) bool {
	return strings.HasPrefix(name, "docs.") || strings.HasPrefix(name, "plan.")
}

func matchesAny(name string, patterns []string) bool {
	for _, p := range patterns {
		if match(p, name) {
			return true
		}
	}
	return false
}

// match supports the only wildcard the shipped scenarios need: a trailing *.
func match(pattern, name string) bool {
	if pattern == name {
		return true
	}
	if strings.HasSuffix(pattern, "*") {
		return strings.HasPrefix(name, strings.TrimSuffix(pattern, "*"))
	}
	return false
}

// IDs is a small test/help surface.
func IDs(list []Skill) []string {
	out := make([]string, 0, len(list))
	for _, s := range list {
		out = append(out, s.ID)
	}
	sort.Strings(out)
	return out
}
