package cron

// The root gate at the HTTP edge: a root task needs a destructive approval and
// the operator typing its name; a service task needs neither.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/store"
	"saopanel/internal/cron"
	cronstore "saopanel/internal/cron/store"
	"saopanel/internal/store/writer"
)

type gateFixture struct {
	m    *Module
	mux  http.Handler
	st   *cronstore.Store
	appr *approval.Service
	q    *fakeQueue
}

func newGateFixture(t *testing.T) *gateFixture {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	w, err := writer.Open(db.SQL(), writer.Options{FlushEvery: 5 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	w.Start(ctx)
	t.Cleanup(func() { cancel(); w.Close(); db.Close() })
	appr, err := approval.New(approval.Options{
		DB: db.SQL(), Writer: w, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now: func() time.Time { return time.Unix(1_700_000_000, 0) },
	})
	if err != nil {
		t.Fatal(err)
	}
	st := cronstore.New(db.SQL(), w, func() time.Time { return time.Unix(1_700_000_000, 0) })
	q := &fakeQueue{}
	m := New(Deps{
		Store: st, Jobs: q, Approvals: appr,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	return &gateFixture{m: m, mux: m.HTTP(), st: st, appr: appr, q: q}
}

func (f *gateFixture) do(t *testing.T, method, path string, body any) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	rr := httptest.NewRecorder()
	f.mux.ServeHTTP(rr, req)
	var out map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	return rr, out
}

func errorCode(out map[string]any) string {
	e, _ := out["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

// TestAServiceTaskIsTheDefaultAndNeedsNoCeremony.
func TestAServiceTaskIsTheDefaultAndNeedsNoCeremony(t *testing.T) {
	f := newGateFixture(t)
	rr, out := f.do(t, http.MethodPost, "/tasks", map[string]any{
		"id": "hello", "name": "hello", "expr": "* * * * *", "command": "/bin/echo hi",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d body=%v", rr.Code, out)
	}
	task := out["task"].(map[string]any)
	if task["run_as"] != cronstore.RunAsService {
		t.Fatalf("run_as = %v, want %q", task["run_as"], cronstore.RunAsService)
	}
}

// TestARootSaveNeedsTheNameTyped: the confirm field is the human step.
func TestARootSaveNeedsTheNameTyped(t *testing.T) {
	f := newGateFixture(t)
	body := map[string]any{
		"id": "cleanup", "name": "night cleanup", "expr": "0 3 * * *",
		"command": "/bin/true", "run_as": "root", "confirm": "nope",
	}
	rr, out := f.do(t, http.MethodPost, "/tasks", body)
	if rr.Code != http.StatusUnprocessableEntity || errorCode(out) != "root_task_confirm_mismatch" {
		t.Fatalf("status = %d code=%q body=%v", rr.Code, errorCode(out), out)
	}
}

// TestARootSaveNeedsAnApproval: the name alone is not enough, and the nonce is
// bound to this exact task.
func TestARootSaveNeedsAnApproval(t *testing.T) {
	f := newGateFixture(t)
	body := map[string]any{
		"id": "cleanup", "name": "night cleanup", "expr": "0 3 * * *",
		"command": "/bin/true", "run_as": "root", "confirm": "night cleanup",
	}
	rr, out := f.do(t, http.MethodPost, "/tasks", body)
	if rr.Code != http.StatusUnprocessableEntity || errorCode(out) != "root_task_needs_approval" {
		t.Fatalf("status = %d code=%q body=%v", rr.Code, errorCode(out), out)
	}
}

// TestARootSaveWithApprovalSucceedsAndIsBound: mint, save, then the same nonce
// on a different command must fail (single use and payload binding).
func TestARootSaveWithApprovalSucceedsAndIsBound(t *testing.T) {
	f := newGateFixture(t)
	body := map[string]any{
		"id": "cleanup", "name": "night cleanup", "expr": "0 3 * * *",
		"command": "/bin/true", "run_as": "root", "confirm": "night cleanup",
	}
	rr, out := f.do(t, http.MethodPost, "/tasks/root-approval", body)
	if rr.Code != http.StatusCreated {
		t.Fatalf("mint status = %d body=%v", rr.Code, out)
	}
	nonce := out["nonce"].(string)
	body["approval"] = nonce
	rr, out = f.do(t, http.MethodPost, "/tasks", body)
	if rr.Code != http.StatusOK {
		t.Fatalf("save status = %d body=%v", rr.Code, out)
	}
	task := out["task"].(map[string]any)
	if task["run_as"] != cronstore.RunAsRoot {
		t.Fatalf("run_as = %v", task["run_as"])
	}

	// Replaying the nonce for a different command is refused and does not create
	// a second task.
	replay := map[string]any{
		"id": "cleanup2", "name": "night cleanup", "expr": "0 3 * * *",
		"command": "/bin/false", "run_as": "root", "confirm": "night cleanup", "approval": nonce,
	}
	rr, out = f.do(t, http.MethodPost, "/tasks", replay)
	if rr.Code == http.StatusOK {
		t.Fatalf("a spent nonce was accepted: %v", out)
	}
}

// TestARootRunNeedsItsOwnApproval: creating the task approves its schedule, not
// an immediate root run.
func TestARootRunNeedsItsOwnApproval(t *testing.T) {
	f := newGateFixture(t)
	body := map[string]any{
		"id": "cleanup", "name": "night cleanup", "expr": "0 3 * * *",
		"command": "/bin/true", "run_as": "root", "confirm": "night cleanup",
	}
	_, out := f.do(t, http.MethodPost, "/tasks/root-approval", body)
	body["approval"] = out["nonce"]
	if rr, out := f.do(t, http.MethodPost, "/tasks", body); rr.Code != http.StatusOK {
		t.Fatalf("save: %d %v", rr.Code, out)
	}

	rr, out := f.do(t, http.MethodPost, "/tasks/cleanup/run", map[string]any{
		"confirm": "night cleanup",
	})
	if rr.Code != http.StatusUnprocessableEntity || errorCode(out) != "root_task_needs_approval" {
		t.Fatalf("run without approval: %d %q %v", rr.Code, errorCode(out), out)
	}

	rr, out = f.do(t, http.MethodPost, "/tasks/root-approval", map[string]any{
		"action": "run", "id": "cleanup", "confirm": "night cleanup",
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("run approval: %d %v", rr.Code, out)
	}
	rr, out = f.do(t, http.MethodPost, "/tasks/cleanup/run", map[string]any{
		"confirm": "night cleanup", "approval": out["nonce"],
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("run: %d %v", rr.Code, out)
	}
}

// TestRootToggleNeedsTheSameGate: enabling a disabled root task schedules a
// privileged command, so it is a root save and needs the typed name plus a
// nonce. A plain toggle used to bypass both gates.
func TestRootToggleNeedsTheSameGate(t *testing.T) {
	f := newGateFixture(t)
	body := map[string]any{
		"id": "cleanup", "name": "night cleanup", "expr": "0 3 * * *",
		"command": "/bin/true", "run_as": "root", "confirm": "night cleanup",
		"enabled": false,
	}
	_, out := f.do(t, http.MethodPost, "/tasks/root-approval", body)
	body["approval"] = out["nonce"]
	if rr, out := f.do(t, http.MethodPost, "/tasks", body); rr.Code != http.StatusOK {
		t.Fatalf("save disabled root task: %d %v", rr.Code, out)
	}

	rr, out := f.do(t, http.MethodPost, "/tasks/cleanup/enable", map[string]any{"enabled": true})
	if rr.Code != http.StatusUnprocessableEntity || errorCode(out) != "root_task_confirm_mismatch" {
		t.Fatalf("enable without name: %d %q %v", rr.Code, errorCode(out), out)
	}
	rr, out = f.do(t, http.MethodPost, "/tasks/cleanup/enable", map[string]any{
		"enabled": true, "confirm": "night cleanup",
	})
	if rr.Code != http.StatusUnprocessableEntity || errorCode(out) != "root_task_needs_approval" {
		t.Fatalf("enable without approval: %d %q %v", rr.Code, errorCode(out), out)
	}

	mintBody := map[string]any{
		"action": "save", "id": "cleanup", "name": "night cleanup",
		"expr": "0 3 * * *", "command": "/bin/true", "run_as": "root",
		"enabled": false, "confirm": "night cleanup",
	}
	rr, minted := f.do(t, http.MethodPost, "/tasks/root-approval", mintBody)
	if rr.Code != http.StatusCreated {
		t.Fatalf("mint toggle approval: %d %v", rr.Code, minted)
	}
	rr, out = f.do(t, http.MethodPost, "/tasks/cleanup/enable", map[string]any{
		"enabled": true, "confirm": "night cleanup", "approval": minted["nonce"],
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("enable with approval: %d %v", rr.Code, out)
	}
}

// TestRootEnableToolRefusesAssistant: the AI path has no way to type a name,
// so even a write approval cannot re-enable a root task.
func TestRootEnableToolRefusesAssistant(t *testing.T) {
	f := newGateFixture(t)
	task := cronstore.Task{
		ID: "root-task", Name: "root task", Expr: "0 3 * * *",
		Command: "/bin/true", Type: cron.TypeShell, RunAs: cronstore.RunAsRoot,
		Enabled: false,
	}
	if _, err := f.st.Save(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	for _, tool := range f.m.Tools() {
		if tool.Name != "cron.enable" {
			continue
		}
		_, err := tool.Call(context.Background(), json.RawMessage(`{"id":"root-task","enabled":true}`))
		if err != ErrRootNeedsHuman {
			t.Fatalf("cron.enable root error = %v, want ErrRootNeedsHuman", err)
		}
		return
	}
	t.Fatal("cron.enable tool not found")
}
