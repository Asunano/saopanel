package agentapi

import (
	"encoding/json"
	"testing"
	"time"
)

// These tests pin the job wire format, not behaviour. A tag or omission rule
// that changes here is a breaking change to the agent API (§2.4).

func intPtr(v int) *int { return &v }

func timePtr(t time.Time) *time.Time { return &t }

func TestJobGoldenQueued(t *testing.T) {
	raw, err := json.Marshal(Job{
		ID: "j1", Kind: "site_backup", Target: "site:blog", Status: "queued",
		Priority: 2, Attempt: 0, Progress: 0, Message: "",
		CreatedAt: fixedTime(), CancelRequested: false, NodeID: "n_7f3a",
	})
	if err != nil {
		t.Fatal(err)
	}
	// started_at, finished_at and exit_code are absent, not zero: a job that
	// has not run has no such facts. message is present but empty because it is
	// a required display field.
	want := `{"id":"j1","kind":"site_backup","target":"site:blog","status":"queued",` +
		`"priority":2,"attempt":0,"progress":0,"message":"",` +
		`"created_at":"2026-12-04T02:54:44Z","cancel_requested":false,"node_id":"n_7f3a"}`
	if string(raw) != want {
		t.Fatalf("queued job drifted:\n got %s\nwant %s", raw, want)
	}
}

func TestJobGoldenFinished(t *testing.T) {
	raw, err := json.Marshal(Job{
		ID: "j2", Kind: "site_backup", Target: "site:blog", Status: "failed",
		Priority: 1, Attempt: 2, Progress: 100, Message: "tar failed",
		ExitCode: intPtr(2), CreatedAt: fixedTime(),
		StartedAt:       timePtr(fixedTime().Add(time.Second)),
		FinishedAt:      timePtr(fixedTime().Add(2 * time.Second)),
		CancelRequested: false, NodeID: "n_7f3a",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"id":"j2","kind":"site_backup","target":"site:blog","status":"failed",` +
		`"priority":1,"attempt":2,"progress":100,"message":"tar failed","exit_code":2,` +
		`"created_at":"2026-12-04T02:54:44Z","started_at":"2026-12-04T02:54:45Z",` +
		`"finished_at":"2026-12-04T02:54:46Z","cancel_requested":false,"node_id":"n_7f3a"}`
	if string(raw) != want {
		t.Fatalf("finished job drifted:\n got %s\nwant %s", raw, want)
	}
}

func TestJobListGoldenEmpty(t *testing.T) {
	raw, err := json.Marshal(JobList{Items: []Job{}, HasMore: false})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"items":[],"has_more":false}`
	if string(raw) != want {
		t.Fatalf("empty job list drifted: got %s, want %s", raw, want)
	}
}

func TestJobLogGolden(t *testing.T) {
	raw, err := json.Marshal(JobLog{
		Seq: 7, TS: fixedTime(), Level: "warn", Stream: "stderr", Line: "disk almost full",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"seq":7,"ts":"2026-12-04T02:54:44Z","level":"warn",` +
		`"stream":"stderr","line":"disk almost full"}`
	if string(raw) != want {
		t.Fatalf("job log drifted:\n got %s\nwant %s", raw, want)
	}
}

func TestJobLogsGoldenEmpty(t *testing.T) {
	raw, err := json.Marshal(JobLogs{Items: []JobLog{}, FirstSeq: 0, NextSeq: 12, Truncated: true})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"items":[],"first_seq":0,"next_seq":12,"truncated":true}`
	if string(raw) != want {
		t.Fatalf("empty job logs drifted: got %s, want %s", raw, want)
	}
}

func TestDomainJobs(t *testing.T) {
	if DomainJobs != "jobs" {
		t.Fatalf("DomainJobs = %q, want jobs", DomainJobs)
	}
}
