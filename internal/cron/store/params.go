package cronstore

// Helpers that turn a stored row into the payload a job child runs.

import (
	"encoding/json"

	"saopanel/internal/cron"
	"saopanel/pkg/protocol"
)

// IsShell reports whether the task runs an argv.
func (t Task) IsShell() bool {
	return t.Type == "" || t.Type == cron.TypeShell
}

// CronPayload is the non-shell payload, or nil for a shell task.
//
// LogRoots is set from the panel's own layout instead of the stored params: the
// browser edits paths, never the set of directories a delete may touch.
func (t Task) CronPayload(logRoots []string) *protocol.CronTask {
	if t.IsShell() {
		return nil
	}
	p := t.Params
	p.Type = string(t.Type)
	if t.Type == cron.TypeLog {
		p.LogRoots = logRoots
	}
	return &p
}

func encodeParams(p cron.Params) string {
	if p.Type == "" && p.Source == "" && p.URL == "" && p.Path == "" {
		return "{}"
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return "{}"
	}
	return string(raw)
}
