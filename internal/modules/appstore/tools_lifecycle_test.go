package appstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"saopanel/internal/appstore/state"
	"saopanel/internal/core/approval"
	"saopanel/internal/jobs"
	"saopanel/pkg/tool"
)

type lifecycleQueue struct {
	mu       sync.Mutex
	specs    []jobs.Spec
	jobs     []jobs.Job
	statuses []jobs.Status
}

func (q *lifecycleQueue) Submit(_ context.Context, spec jobs.Spec) (jobs.Job, bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.specs = append(q.specs, spec)
	status := jobs.StatusSucceeded
	if len(q.statuses) > len(q.jobs) {
		status = q.statuses[len(q.jobs)]
	}
	job := jobs.Job{
		ID: fmt.Sprintf("j%d", len(q.jobs)+1), Kind: spec.Kind, Target: spec.Target,
		Status: status, CreatedAt: time.Unix(int64(len(q.jobs)+1), 0),
	}
	q.jobs = append(q.jobs, job)
	return job, true, nil
}

func (q *lifecycleQueue) List(context.Context, int) ([]jobs.Job, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]jobs.Job(nil), q.jobs...), nil
}

func (q *lifecycleQueue) Cancel(context.Context, string) (jobs.Job, error) {
	return jobs.Job{}, nil
}

func (q *lifecycleQueue) submitted() []jobs.Spec {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]jobs.Spec(nil), q.specs...)
}

func newLifecycleModule(t *testing.T, rec *state.Record, q Queue) *Module {
	t.Helper()
	dir := t.TempDir()
	writeBootManifest(t, dir, "redis", false)
	st := newMemoryState()
	if rec != nil {
		st.rec[rec.ID] = *rec
	}
	return New(Deps{State: st, Jobs: q, ManifestDir: dir})
}

func callLifecycleTool(t *testing.T, m *Module, ctx context.Context, name, body string) (any, error) {
	t.Helper()
	for _, tl := range m.Tools() {
		if tl.Name == name {
			return tl.Call(ctx, json.RawMessage(body))
		}
	}
	t.Fatalf("tool %s is not registered", name)
	return nil, nil
}

func lifecycleErrorCode(err error) string {
	var coded *lifecycleToolError
	if errors.As(err, &coded) {
		return coded.code
	}
	return ""
}

func TestLifecycleToolsDeclaredAsWrites(t *testing.T) {
	m := New(Deps{State: newMemoryState(), Jobs: &lifecycleQueue{}, ManifestDir: t.TempDir()})
	byName := map[string]tool.Tool{}
	for _, tl := range m.Tools() {
		byName[tl.Name] = tl
	}
	for _, name := range []string{"appstore.start", "appstore.stop", "appstore.restart"} {
		tl, ok := byName[name]
		if !ok {
			t.Fatalf("%s is not registered", name)
		}
		if tl.Risk != tool.RiskWrite || !tl.Risk.NeedsApproval() {
			t.Fatalf("%s risk = %v, want write", name, tl.Risk)
		}
		if !strings.Contains(string(tl.Schema), `"id"`) {
			t.Fatalf("%s schema has no id: %s", name, tl.Schema)
		}
	}
	if !strings.Contains(string(byName["appstore.stop"].Schema), `"required":["id","confirm"]`) {
		t.Fatalf("stop schema must require confirm: %s", byName["appstore.stop"].Schema)
	}
}

func TestStopRequiresMatchingConfirm(t *testing.T) {
	q := &lifecycleQueue{}
	m := newLifecycleModule(t, &state.Record{ID: "redis", State: state.Running}, q)

	_, err := callLifecycleTool(t, m, context.Background(), "appstore.stop", `{"id":"redis"}`)
	if lifecycleErrorCode(err) != codeAppConfirmRequired {
		t.Fatalf("missing confirm = %v", err)
	}
	_, err = callLifecycleTool(t, m, context.Background(), "appstore.stop", `{"id":"redis","confirm":"other"}`)
	if lifecycleErrorCode(err) != codeAppConfirmInvalid {
		t.Fatalf("wrong confirm = %v", err)
	}
	if got := len(q.submitted()); got != 0 {
		t.Fatalf("refused stops submitted %d job(s)", got)
	}

	if _, err := callLifecycleTool(t, m, context.Background(), "appstore.stop",
		`{"id":"redis","confirm":"redis"}`); err != nil {
		t.Fatalf("valid stop: %v", err)
	}
	specs := q.submitted()
	if len(specs) != 1 || specs[0].Kind != jobs.KindAppStop || specs[0].Target != "redis" {
		t.Fatalf("stop job = %+v", specs)
	}
}

func TestLifecycleStateRefusals(t *testing.T) {
	cases := []struct {
		name string
		rec  *state.Record
		tool string
		body string
		want string
	}{
		{"unknown", nil, "appstore.start", `{"id":"missing"}`, "app_not_found"},
		{"not installed", nil, "appstore.start", `{"id":"redis"}`, "not_installed"},
		{"installing", &state.Record{ID: "redis", State: state.Installing},
			"appstore.start", `{"id":"redis"}`, "app_busy"},
		{"removing", &state.Record{ID: "redis", State: state.Removing},
			"appstore.stop", `{"id":"redis","confirm":"redis"}`, "app_busy"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newLifecycleModule(t, tc.rec, &lifecycleQueue{})
			_, err := callLifecycleTool(t, m, context.Background(), tc.tool, tc.body)
			if got := lifecycleErrorCode(err); got != tc.want {
				t.Fatalf("code = %q, want %q (err=%v)", got, tc.want, err)
			}
		})
	}
}

func TestLifecycleRejectsWrongState(t *testing.T) {
	cases := []struct {
		name  string
		tool  string
		state state.State
		body  string
		want  string
	}{
		{"start running", "appstore.start", state.Running, `{"id":"redis"}`, codeAppAlreadyRunning},
		{"stop stopped", "appstore.stop", state.Stopped, `{"id":"redis","confirm":"redis"}`, codeAppAlreadyStopped},
		{"restart stopped", "appstore.restart", state.Stopped, `{"id":"redis"}`, codeAppNotRunning},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newLifecycleModule(t, &state.Record{ID: "redis", State: tc.state}, &lifecycleQueue{})
			_, err := callLifecycleTool(t, m, context.Background(), tc.tool, tc.body)
			if got := lifecycleErrorCode(err); got != tc.want {
				t.Fatalf("code = %q, want %q (err=%v)", got, tc.want, err)
			}
		})
	}
}

func TestLifecycleToolsAllowEmptyRoleAndDenyOperator(t *testing.T) {
	q := &lifecycleQueue{}
	m := newLifecycleModule(t, &state.Record{ID: "redis", State: state.Stopped}, q)
	operator := approval.WithRole(context.Background(), "operator")
	_, err := callLifecycleTool(t, m, operator, "appstore.start", `{"id":"redis"}`)
	if lifecycleErrorCode(err) != codeAppstoreAdmin {
		t.Fatalf("operator = %v", err)
	}
	if got := len(q.submitted()); got != 0 {
		t.Fatalf("operator submitted %d job(s)", got)
	}

	if _, err := callLifecycleTool(t, m, context.Background(), "appstore.start",
		`{"id":"redis"}`); err != nil {
		t.Fatalf("empty role: %v", err)
	}
	if got := len(q.submitted()); got != 1 {
		t.Fatalf("empty role submitted %d job(s), want 1", got)
	}
}

func TestStartAndStopSubmitLifecycleJobs(t *testing.T) {
	cases := []struct {
		name  string
		tool  string
		state state.State
		body  string
		kind  jobs.Kind
	}{
		{"start", "appstore.start", state.Stopped, `{"id":"redis"}`, jobs.KindAppStart},
		{"stop", "appstore.stop", state.Running, `{"id":"redis","confirm":"redis"}`, jobs.KindAppStop},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := &lifecycleQueue{}
			m := newLifecycleModule(t, &state.Record{ID: "redis", State: tc.state}, q)
			if _, err := callLifecycleTool(t, m, context.Background(), tc.tool, tc.body); err != nil {
				t.Fatalf("call: %v", err)
			}
			specs := q.submitted()
			if len(specs) != 1 || specs[0].Kind != tc.kind || specs[0].Target != "redis" {
				t.Fatalf("submitted = %+v", specs)
			}
		})
	}
}

func TestRestartSubmitsStopThenStart(t *testing.T) {
	q := &lifecycleQueue{}
	m := newLifecycleModule(t, &state.Record{ID: "redis", State: state.Running}, q)
	result, err := callLifecycleTool(t, m, context.Background(), "appstore.restart", `{"id":"redis"}`)
	if err != nil {
		t.Fatalf("restart: %v", err)
	}
	specs := q.submitted()
	if len(specs) != 2 || specs[0].Kind != jobs.KindAppStop || specs[1].Kind != jobs.KindAppStart {
		t.Fatalf("restart jobs = %+v", specs)
	}
	out, ok := result.(map[string]any)
	if !ok || out["action"] != appActionRestart {
		t.Fatalf("result = %#v", result)
	}
	if _, ok := out["stop_job"]; !ok {
		t.Fatalf("result has no stop_job: %#v", result)
	}
	if _, ok := out["job"]; !ok {
		t.Fatalf("result has no start job: %#v", result)
	}
}

func TestRestartDoesNotStartWhenStopFails(t *testing.T) {
	q := &lifecycleQueue{statuses: []jobs.Status{jobs.StatusFailed}}
	m := newLifecycleModule(t, &state.Record{ID: "redis", State: state.Running}, q)
	_, err := callLifecycleTool(t, m, context.Background(), "appstore.restart", `{"id":"redis"}`)
	if got := lifecycleErrorCode(err); got != codeAppRestartFailed {
		t.Fatalf("code = %q, want %q (err=%v)", got, codeAppRestartFailed, err)
	}
	specs := q.submitted()
	if len(specs) != 1 || specs[0].Kind != jobs.KindAppStop {
		t.Fatalf("restart submitted after stop failure: %+v", specs)
	}
}
