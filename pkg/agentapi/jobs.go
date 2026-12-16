package agentapi

import "time"

// DomainJobs is the job domain name in Capabilities.Domains. It lives here,
// with the job DTOs, because the domain lands together with the endpoints:
// types.go names the first three domains and every later one is added with its
// payload types instead of in a central list.
const DomainJobs = "jobs"

// Job is one node job (agent-api §9.12, §10). It is the payload of
// GET /v1/jobs/{id} and of both answers to POST /v1/jobs/{id}/cancel.
//
// ID is the job's own handle; Kind and Target say what it does without exposing
// the spec. Status is the state machine name from §10.1 (queued, running,
// interrupted, succeeded, failed, canceled, timeout); it stays a string because
// the panel must render a state it does not know rather than fail to decode it.
//
// ExitCode, StartedAt and FinishedAt are pointers because "exited with 0",
// "never started" and "still running" are different facts: the zero value of an
// int or a time would invent one. CancelRequested reports that a cancel has been
// accepted, not that the job has stopped — the terminal status is the proof of
// that.
type Job struct {
	ID              string     `json:"id"`
	Kind            string     `json:"kind"`
	Target          string     `json:"target"`
	Status          string     `json:"status"`
	Priority        int        `json:"priority"`
	Attempt         int        `json:"attempt"`
	Progress        int        `json:"progress"`
	Message         string     `json:"message"`
	ExitCode        *int       `json:"exit_code,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	StartedAt       *time.Time `json:"started_at,omitempty"`
	FinishedAt      *time.Time `json:"finished_at,omitempty"`
	CancelRequested bool       `json:"cancel_requested"`
	NodeID          string     `json:"node_id"`
}

// JobList is the payload of GET /v1/jobs. Items is always an array (never
// null), newest first. HasMore says the page was cut, not that a cursor exists:
// P4a-2 lists without one, so a client refetches rather than continues.
type JobList struct {
	Items   []Job `json:"items"`
	HasMore bool  `json:"has_more"`
}

// JobLog is one retained log line of a job. Seq is per job and monotonic, and
// is the only cursor a client needs; TS is the repository clock, not the
// child process's clock.
type JobLog struct {
	Seq    int64     `json:"seq"`
	TS     time.Time `json:"ts"`
	Level  string    `json:"level"`
	Stream string    `json:"stream"`
	Line   string    `json:"line"`
}

// JobLogs is the payload of GET /v1/jobs/{id}/logs — the polling fallback while
// there is no SSE events stream.
//
// FirstSeq is the seq of the first line in this page (0 for an empty page), and
// NextSeq is what to send as after_seq on the next poll: the last line's seq, or
// the request's after_seq when nothing was new. Truncated reports that the
// requested window starts before the retained ring, so lines were already
// dropped and a client that missed them cannot recover them here.
type JobLogs struct {
	Items     []JobLog `json:"items"`
	FirstSeq  int64    `json:"first_seq"`
	NextSeq   int64    `json:"next_seq"`
	Truncated bool     `json:"truncated"`
}
