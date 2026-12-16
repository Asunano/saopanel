package agentapi

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestCronTaskGolden pins the cron wire shape: version/etag are the concurrency
// fields, params stays a JSON object, and expected_version is request-only.
func TestCronTaskGolden(t *testing.T) {
	ts := fixedTime()
	raw, err := json.Marshal(CronTask{
		ID: "nightly", Name: "Nightly", Expr: "0 3 * * *", Command: "/bin/true",
		Backend: "internal", Overlap: "skip", TimeoutSec: 30, Enabled: true,
		Type: "shell", Params: json.RawMessage(`{}`), CatchUp: false, RunAs: "saopanel",
		NextRunAt: &ts, LastRunAt: &ts, LastStatus: "succeeded", LastJobID: "job_1",
		Version: 2, ETag: `"cron:nightly:2"`, CreatedAt: ts, UpdatedAt: ts,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"id":"nightly","name":"Nightly","expr":"0 3 * * *","command":"/bin/true",` +
		`"backend":"internal","overlap":"skip","timeout_sec":30,"enabled":true,` +
		`"type":"shell","params":{},"catch_up":false,"run_as":"saopanel",` +
		`"next_run_at":"2026-12-04T02:54:44Z","last_run_at":"2026-12-04T02:54:44Z",` +
		`"last_status":"succeeded","last_job_id":"job_1","version":2,` +
		`"etag":"\"cron:nightly:2\"","created_at":"2026-12-04T02:54:44Z",` +
		`"updated_at":"2026-12-04T02:54:44Z"}`
	if string(raw) != want {
		t.Fatalf("cron task drifted:\n got %s\nwant %s", raw, want)
	}

	raw, err = json.Marshal(CronTask{ID: "edit", ExpectedVersion: cronVersionPtr(3)})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(raw); !strings.Contains(got, `"expected_version":3`) {
		t.Fatalf("expected_version encoding = %s", got)
	}
}

func cronVersionPtr(v int) *int { return &v }

func TestCronListsEmptyItemsAreArrays(t *testing.T) {
	raw, err := json.Marshal(CronTaskList{Items: []CronTask{}})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"items":[]}` {
		t.Fatalf("task list = %s", raw)
	}
	raw, err = json.Marshal(CronRunList{Items: []CronRun{}})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"items":[]}` {
		t.Fatalf("run list = %s", raw)
	}
}

func TestDomainCron(t *testing.T) {
	if DomainCron != "cron" {
		t.Fatalf("DomainCron = %q, want cron", DomainCron)
	}
}
