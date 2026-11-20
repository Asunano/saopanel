package cron

// The id-scoped endpoints: the {id} wildcard has to be read from the mux that
// actually served the request.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"saopanel/internal/jobs"
)

func TestTaskIDComesFromTheServeMux(t *testing.T) {
	mux := http.NewServeMux()
	var seen string
	mux.HandleFunc("GET /tasks/{id}/history", func(w http.ResponseWriter, r *http.Request) {
		seen = taskID(r)
	})
	req := httptest.NewRequest(http.MethodGet, "/tasks/every-minute/history", nil)
	mux.ServeHTTP(httptest.NewRecorder(), req)
	if seen != "every-minute" {
		t.Fatalf("taskID = %q, want every-minute", seen)
	}
}

// TestHistoryFindsRunsOfOneTask: a run is a job whose target is the task id.
func TestHistoryFindsRunsOfOneTask(t *testing.T) {
	q := &fakeQueue{list: []jobs.Job{
		{ID: "j1", Kind: jobs.KindCronRun, Target: "every-minute", Status: jobs.StatusSucceeded},
		{ID: "j2", Kind: jobs.KindCronRun, Target: "other", Status: jobs.StatusSucceeded},
	}}
	m := New(Deps{Jobs: q})
	got, err := m.History(context.Background(), "every-minute", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "j1" {
		t.Fatalf("history = %+v, want only j1", got)
	}
}
