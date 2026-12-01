// Package automation implements the daily read-only inspection and its
// notification hook. It never repairs anything: a finding is a report row, not
// an action. Any repair still goes through the normal approval path.
package automation

import (
	"context"
	"time"
)

// Config is the single automation row.
type Config struct {
	Enabled    bool     `json:"enabled"`
	Hour       int      `json:"hour"`
	Minute     int      `json:"minute"`
	ChannelIDs []string `json:"channel_ids"`
	LastRunAt  int64    `json:"last_run_at"`
	LastDocID  string   `json:"last_doc_id"`
	UpdatedAt  int64    `json:"updated_at"`
}

// ModuleStatus is the registry slice the survey needs.
type ModuleStatus struct {
	Name    string `json:"name"`
	Title   string `json:"title"`
	Enabled bool   `json:"enabled"`
	Health  string `json:"health"`
}

// Report is the inspection payload. Every section is best-effort: a missing
// table becomes a note instead of failing the whole run.
type Report struct {
	GeneratedAt time.Time       `json:"generated_at"`
	Health      string          `json:"health"`
	Modules     []ModuleStatus  `json:"modules"`
	Nodes       NodeSummary     `json:"nodes"`
	Sites       int             `json:"sites"`
	Databases   int             `json:"databases"`
	Security    SecuritySummary `json:"security"`
	Backups     BackupSummary   `json:"backups"`
	Findings    []string        `json:"findings"`
}

// NodeSummary uses recent metric samples as the online signal. That is the
// same evidence the monitor page charts, not a separate liveness guess.
type NodeSummary struct {
	Online int    `json:"online"`
	Source string `json:"source"`
}

// SecuritySummary deliberately contains counts only; no secret, token or
// password hash ever enters a report or a webhook body.
type SecuritySummary struct {
	TwoFactorEnabled bool `json:"two_factor_enabled"`
	LoginFailures24h int  `json:"login_failures_24h"`
	ActiveAlerts     int  `json:"active_alerts"`
}

// BackupSummary is the recent site-backup catalog view.
type BackupSummary struct {
	Last24h int   `json:"last_24h"`
	Failed  int   `json:"failed"`
	Latest  int64 `json:"latest"`
}

// Delivery reports what the notifier actually did.
type Delivery struct {
	Configured int      `json:"configured"`
	Delivered  int      `json:"delivered"`
	Failed     int      `json:"failed"`
	Errors     []string `json:"errors,omitempty"`
}

// RunResult is returned by POST /automation/run and stored in the docs entry.
type RunResult struct {
	Report   Report   `json:"report"`
	DocID    string   `json:"doc_id"`
	Delivery Delivery `json:"delivery"`
}

// Notifier is the extension point for monitor's webhook channels. A nil
// notifier is valid: the report is still stored in the board.
type Notifier interface {
	Notify(ctx context.Context, report Report, channelIDs []string) (Delivery, error)
}
