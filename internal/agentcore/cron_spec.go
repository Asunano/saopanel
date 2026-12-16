package agentcore

// The spec_json a cron_run node job carries. It is a snapshot of the task
// definition taken when its window fired; the executor runs what was scheduled,
// not what the row says minutes later.

import (
	"encoding/json"
	"strings"

	"saopanel/internal/core/cronrepo"
)

// cronJobSpec is the spec_json a cron_run node job carries.
//
// It is a snapshot of the definition taken when the window fired: the executor
// runs what was scheduled, not what the row says minutes later. Params stays the
// verbatim payload object the row stores, so a typed task's fields survive the
// trip without a second representation.
type cronJobSpec struct {
	TaskID     string          `json:"task_id"`
	RunAs      string          `json:"run_as"`
	TimeoutSec int             `json:"timeout_sec"`
	Type       string          `json:"type"`
	Command    string          `json:"command"`
	Params     json.RawMessage `json:"params"`
}

// cronJobSpecFor is the spec of one task's runs. An empty or unparsable params
// column falls back to an empty object: the row was written by something other
// than the API, and the executor reports the missing payload with a better
// message than a marshal error would give.
func cronJobSpecFor(t cronrepo.Task) cronJobSpec {
	params := json.RawMessage(t.Params)
	if len(params) == 0 || !json.Valid(params) {
		params = json.RawMessage("{}")
	}
	typ := strings.TrimSpace(t.Type)
	if typ == "" {
		typ = cronrepo.TypeShell
	}
	return cronJobSpec{
		TaskID:     t.ID,
		RunAs:      t.RunAs,
		TimeoutSec: t.TimeoutSec,
		Type:       typ,
		Command:    t.Command,
		Params:     params,
	}
}

// cronJobSpecOf encodes the spec for the jobs row.
func cronJobSpecOf(t cronrepo.Task) ([]byte, error) {
	return json.Marshal(cronJobSpecFor(t))
}
