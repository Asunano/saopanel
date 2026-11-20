package cron

// The id-scoped endpoints: the {id} wildcard has to be read from the mux that
// actually served the request.

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"testing"

	"saopanel/internal/jobs"
	"saopanel/pkg/tool"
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

// TestCronWriteToolsVisible: risk decides approval, roots only constrain path
// arguments. The three write tools take no path, so they declare no roots - and
// they must still be in the assistant's list, or the panel can click what the
// assistant cannot do.
func TestCronWriteToolsVisible(t *testing.T) {
	m := New(Deps{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	names := map[string]tool.Tool{}
	for _, tl := range m.Tools() {
		names[tl.Name] = tl
	}
	for _, want := range []string{"cron.create", "cron.update", "cron.delete",
		"cron.enable", "cron.run", "cron.list", "cron.history"} {
		if _, ok := names[want]; !ok {
			t.Fatalf("%s is missing from Tools(): %v", want, keys(names))
		}
	}
	for _, write := range []string{"cron.create", "cron.update", "cron.delete"} {
		if !names[write].Risk.NeedsApproval() {
			t.Fatalf("%s does not need approval", write)
		}
	}
}

func keys(m map[string]tool.Tool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
