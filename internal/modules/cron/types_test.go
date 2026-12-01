package cron

import (
	"net/http"
	"testing"
	"time"

	"saopanel/internal/jobs"
)

// TestAURLTaskRunsWithItsPayload: the queue must receive the typed payload, not
// an empty argv, and the task's HTTP timeout must travel with it.
func TestAURLTaskRunsWithItsPayload(t *testing.T) {
	f := newGateFixture(t)
	rr, out := f.do(t, http.MethodPost, "/tasks", map[string]any{
		"id": "health", "name": "health", "expr": "*/5 * * * *", "type": "url",
		"params": map[string]any{
			"url": "https://example.com/health", "expect_status": 204,
			"expect_contains": "ok", "allow_private": false,
		},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("save status = %d body=%v", rr.Code, out)
	}
	rr, out = f.do(t, http.MethodPost, "/tasks/health/run", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("run status = %d body=%v", rr.Code, out)
	}
	spec := f.q.last
	if spec.Cron == nil || spec.Cron.Type != "url" {
		t.Fatalf("spec.cron = %+v", spec.Cron)
	}
	if spec.Cron.URL != "https://example.com/health" || spec.Cron.ExpectStatus != 204 {
		t.Fatalf("payload = %+v", spec.Cron)
	}
	if len(spec.Command) != 0 {
		t.Fatalf("typed task carried argv %v", spec.Command)
	}
	if spec.RuntimeMaxSec != 30 {
		t.Fatalf("runtime_max_sec = %d, want 30", spec.RuntimeMaxSec)
	}
}

// TestTheListCarriesTheLatestResultAndPresets: "submitted" is not a result, so
// the view reads the newest job and adds the directories the form needs.
func TestTheListCarriesTheLatestResultAndPresets(t *testing.T) {
	f := newGateFixture(t)
	if rr, out := f.do(t, http.MethodPost, "/tasks", map[string]any{
		"id": "health", "name": "health", "expr": "*/5 * * * *", "type": "url",
		"params": map[string]any{"url": "https://example.com/health"},
	}); rr.Code != http.StatusOK {
		t.Fatalf("save status = %d body=%v", rr.Code, out)
	}
	started := time.Unix(1_700_000_000, 0)
	f.q.list = []jobs.Job{{
		ID: "j9", Kind: jobs.KindCronRun, Target: "health",
		Status: jobs.StatusSucceeded, StartedAt: started,
		FinishedAt: started.Add(1500 * time.Millisecond), Message: "",
	}}
	rr, out := f.do(t, http.MethodGet, "/tasks", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("list status = %d", rr.Code)
	}
	tasks, _ := out["tasks"].([]any)
	if len(tasks) != 1 {
		t.Fatalf("tasks = %v", out["tasks"])
	}
	row := tasks[0].(map[string]any)
	if row["last_status"] != "succeeded" || row["last_duration_ms"].(float64) != 1500 {
		t.Fatalf("row = %v", row)
	}
	presets, _ := out["presets"].(map[string]any)
	for _, key := range []string{"web_root", "logs", "backups", "database_backups"} {
		if presets[key] == "" {
			t.Fatalf("preset %s is empty: %v", key, presets)
		}
	}
}
