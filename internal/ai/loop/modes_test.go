package loop

// Access modes, full-mode roots and plan grants.

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"saopanel/internal/ai/client"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/registry"
	"saopanel/pkg/tool"
)

// modeApprovals records every create/approve call and mints stable ids.
type modeApprovals struct {
	mu         sync.Mutex
	created    []approval.Request
	approved   []string
	by         []string
	next       int
	approveErr error
}

func (a *modeApprovals) Create(_ context.Context, req approval.Request) (approval.Approval, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.next++
	a.created = append(a.created, req)
	return approval.Approval{ID: "ap_" + itoa(a.next), Nonce: "nonce_" + itoa(a.next), Tool: req.Tool}, nil
}

func (a *modeApprovals) Approve(_ context.Context, id, by string) (approval.Approval, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.approveErr != nil {
		return approval.Approval{}, a.approveErr
	}
	a.approved = append(a.approved, id)
	a.by = append(a.by, by)
	return approval.Approval{ID: id, Status: approval.Approved}, nil
}

func (a *modeApprovals) Reject(context.Context, string, string, string) (approval.Approval, error) {
	return approval.Approval{}, nil
}

func (a *modeApprovals) Get(_ context.Context, id string) (approval.Approval, error) {
	return approval.Approval{ID: id, Status: approval.Pending}, nil
}

// modeInvoker records each invoke request and succeeds.
type modeInvoker struct {
	mu   sync.Mutex
	reqs []invoke.Request
}

func (i *modeInvoker) Invoke(_ context.Context, req invoke.Request) (invoke.Envelope, int) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.reqs = append(i.reqs, req)
	return invoke.Envelope{OK: true, Data: map[string]any{"ok": true}}, 200
}

func (i *modeInvoker) count() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return len(i.reqs)
}

func (i *modeInvoker) last() invoke.Request {
	i.mu.Lock()
	defer i.mu.Unlock()
	if len(i.reqs) == 0 {
		return invoke.Request{}
	}
	return i.reqs[len(i.reqs)-1]
}

func modeRegistry(t *testing.T, owner string, roots tool.Resources, tools ...tool.Tool) *registry.Registry {
	t.Helper()
	reg := registry.New()
	if err := reg.RegisterToolProviderWithResources(owner, roots, tools...); err != nil {
		t.Fatalf("register %s: %v", owner, err)
	}
	return reg
}

func pathToolNamed(name string, risk tool.Risk, keys ...string) tool.Tool {
	return tool.Tool{
		Name: name, Risk: risk, PathParams: keys,
		Call: func(context.Context, json.RawMessage) (any, error) { return map[string]any{"ok": true}, nil },
	}
}

func modeRunner(reg *registry.Registry, pol *policy.Policy, appr Approvals, inv Invoker) *Runner {
	return &Runner{
		reg: reg, pol: pol, approvals: appr, invoker: inv,
		log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		now:    func() time.Time { return time.Unix(1_800_000_000, 0) },
		limits: DefaultLimits(),
	}
}

func runCall(t *testing.T, r *Runner, s *Session, name, args string) (bool, []captured) {
	t.Helper()
	emit, evs := capture()
	pending, err := r.handleCall(context.Background(), s, client.ToolCall{
		ID: "call_1", Name: name, Args: json.RawMessage(args),
	}, emit)
	if err != nil {
		t.Fatalf("handleCall %s: %v", name, err)
	}
	return pending, *evs
}

func resultSummary(t *testing.T, evs []captured) string {
	t.Helper()
	for _, e := range evs {
		if e.name == EventToolResult {
			return e.data.(toolResultPayload).Summary
		}
	}
	t.Fatalf("no tool_result in %+v", evs)
	return ""
}

func TestReadModeRefusesWritesWithoutApprovalOrInvoke(t *testing.T) {
	reg := modeRegistry(t, "site", tool.Resources{Roots: []string{"$managed"}},
		pathToolNamed("site.create", tool.RiskWrite, "root"))
	appr, inv := &modeApprovals{}, &modeInvoker{}
	r := modeRunner(reg, policy.New(policy.Options{DataDir: t.TempDir()}), appr, inv)
	s := &Session{ID: "sess_read", AccessMode: "read"}

	_, evs := runCall(t, r, s, "site.create", `{"domains":["a.example.com"]}`)
	if got := resultSummary(t, evs); !strings.Contains(got, CodeModeReadOnly) || !strings.Contains(got, "仅查看模式") {
		t.Fatalf("tool result = %q, want mode_read_only 仅查看模式", got)
	}
	if len(appr.created) != 0 {
		t.Fatalf("read mode created %d approvals, want 0", len(appr.created))
	}
	if inv.count() != 0 {
		t.Fatalf("read mode invoked %d times, want 0", inv.count())
	}
}

func TestWorkspaceModeDeniesOtherOwnersAndDestructive(t *testing.T) {
	siteReg := modeRegistry(t, "site", tool.Resources{Roots: []string{"$managed"}},
		pathToolNamed("site.create", tool.RiskWrite, "root"),
		pathToolNamed("site.delete", tool.RiskDestructive, "id"))
	if err := siteReg.RegisterToolProvider("docker",
		pathToolNamed("docker.restart", tool.RiskWrite)); err != nil {
		t.Fatal(err)
	}
	appr, inv := &modeApprovals{}, &modeInvoker{}
	r := modeRunner(siteReg, policy.New(policy.Options{DataDir: t.TempDir()}), appr, inv)

	// docker.restart: owner not in {site, files}.
	s := &Session{ID: "sess_ws", AccessMode: "workspace"}
	_, evs := runCall(t, r, s, "docker.restart", `{"id":"x"}`)
	if got := resultSummary(t, evs); !strings.Contains(got, CodeModeWorkspaceDenied) {
		t.Fatalf("docker.restart result = %q, want %s", got, CodeModeWorkspaceDenied)
	}
	if len(appr.created) != 0 || inv.count() != 0 {
		t.Fatalf("workspace denial minted approval or invoked: appr=%d inv=%d", len(appr.created), inv.count())
	}

	// site.delete: destructive is denied in workspace mode.
	_, evs = runCall(t, r, s, "site.delete", `{"id":"x"}`)
	if got := resultSummary(t, evs); !strings.Contains(got, CodeModeDestructiveDenied) {
		t.Fatalf("site.delete result = %q, want %s", got, CodeModeDestructiveDenied)
	}

	// site.create: allowed owner, reaches the approval gate.
	pending, _ := runCall(t, r, s, "site.create", `{"domains":["a.example.com"]}`)
	if !pending || s.Pending == nil {
		t.Fatalf("site.create did not suspend for approval (pending=%v)", pending)
	}
	if len(appr.created) != 1 {
		t.Fatalf("approvals created = %d, want 1", len(appr.created))
	}
}

func TestFullModeInvokeCarriesRootOverrideAndSkipsProviderRoots(t *testing.T) {
	reg := modeRegistry(t, "files", tool.Resources{Roots: []string{"$managed"}},
		pathToolNamed("files.read", tool.RiskRead, "path"),
		pathToolNamed("files.write", tool.RiskWrite, "path"))
	dir := t.TempDir()
	pol := policy.New(policy.Options{DataDir: dir})
	appr, inv := &modeApprovals{}, &modeInvoker{}
	r := modeRunner(reg, pol, appr, inv)
	s := &Session{ID: "sess_full", AccessMode: "full"}

	_, evs := runCall(t, r, s, "files.read", `{"path":"/etc/hostname"}`)
	if got := resultSummary(t, evs); strings.Contains(got, CodeOutsideRoots) {
		t.Fatalf("full mode refused provider roots: %q", got)
	}
	if inv.count() != 1 {
		t.Fatalf("invoke calls = %d, want 1", inv.count())
	}
	if roots := inv.last().AllowRoots; len(roots) != 1 || roots[0] != "/" {
		t.Fatalf("AllowRoots = %v, want [/]", roots)
	}

	// A site root outside $managed is not refused by the panel in full mode.
	pending, _ := runCall(t, r, s, "files.write", `{"path":"/etc/hosts"}`)
	if !pending || s.Pending == nil || len(s.Pending.Args) == 0 {
		t.Fatal("full mode write did not reach approval")
	}
}

func TestApprovalPlanPayloadOmitsDestructiveAndAskMode(t *testing.T) {
	reg := modeRegistry(t, "site", tool.Resources{Roots: []string{"$managed"}},
		pathToolNamed("site.list", tool.RiskRead),
		pathToolNamed("site.create", tool.RiskWrite),
		pathToolNamed("site.delete", tool.RiskDestructive))
	appr, inv := &modeApprovals{}, &modeInvoker{}
	r := modeRunner(reg, policy.New(policy.Options{DataDir: t.TempDir()}), appr, inv)

	s := &Session{ID: "sess_plan", AccessMode: "workspace", ApprovalMode: "plan"}
	_, evs := runCall(t, r, s, "site.create", `{"domains":["a.example.com"]}`)
	var payload approvalPayload
	for _, e := range evs {
		if e.name == EventApproval {
			payload = e.data.(approvalPayload)
		}
	}
	if payload.Plan == nil {
		t.Fatal("plan mode approval carried no plan")
	}
	if payload.Plan.PlanID != payload.ApprovalID || payload.Plan.Scope != "turn" ||
		payload.Plan.Mode != "workspace" || payload.Plan.Remaining != minInt(DefaultLimits().PerTurn, 20) {
		t.Fatalf("plan payload = %+v", payload.Plan)
	}
	hasCreate, hasDelete := false, false
	for _, name := range payload.Plan.Tools {
		if name == "site.create" {
			hasCreate = true
		}
		if name == "site.delete" {
			hasDelete = true
		}
	}
	if !hasCreate || hasDelete {
		t.Fatalf("plan tools = %v, want site.create and no site.delete", payload.Plan.Tools)
	}

	// ask mode carries no plan.
	s2 := &Session{ID: "sess_ask", AccessMode: "workspace", ApprovalMode: "ask"}
	_, evs = runCall(t, r, s2, "site.create", `{"domains":["b.example.com"]}`)
	for _, e := range evs {
		if e.name == EventApproval && e.data.(approvalPayload).Plan != nil {
			t.Fatalf("ask mode carried a plan: %+v", e.data)
		}
	}

	// destructive calls never offer a plan.
	s3 := &Session{ID: "sess_del", AccessMode: "full", ApprovalMode: "plan"}
	_, evs = runCall(t, r, s3, "site.delete", `{"id":"x"}`)
	for _, e := range evs {
		if e.name == EventApproval && e.data.(approvalPayload).Plan != nil {
			t.Fatalf("destructive approval carried a plan: %+v", e.data)
		}
	}
}

func newGrantRunner(t *testing.T) (*Runner, *modeApprovals, *modeInvoker) {
	t.Helper()
	reg := modeRegistry(t, "site", tool.Resources{Roots: []string{"$managed"}},
		pathToolNamed("site.create", tool.RiskWrite),
		pathToolNamed("site.delete", tool.RiskDestructive))
	if err := reg.RegisterToolProvider("docker", pathToolNamed("docker.restart", tool.RiskWrite)); err != nil {
		t.Fatal(err)
	}
	appr, inv := &modeApprovals{}, &modeInvoker{}
	r := modeRunner(reg, policy.New(policy.Options{DataDir: t.TempDir()}), appr, inv)
	return r, appr, inv
}

func TestGrantAutoAllowsCoveredCall(t *testing.T) {
	r, appr, inv := newGrantRunner(t)
	s := &Session{ID: "sess_grant", AccessMode: "full", ApprovalMode: "plan"}
	s.Grant = &Grant{PlanID: "ap_plan", Owners: map[string]bool{"site": true},
		Remaining: 2, Expires: r.timeNow().Add(time.Minute)}

	pending, evs := runCall(t, r, s, "site.create", `{"domains":["a.example.com"]}`)
	if pending || s.Pending != nil {
		t.Fatal("grant-covered call popped approval")
	}
	if len(appr.created) != 1 || len(appr.approved) != 1 || appr.by[0] != "plan:ap_plan" {
		t.Fatalf("auto approval create=%d approve=%d by=%v", len(appr.created), len(appr.approved), appr.by)
	}
	if inv.count() != 1 || inv.last().Approval != "nonce_1" {
		t.Fatalf("invoke = %d req=%+v", inv.count(), inv.last())
	}
	if s.Grant.Remaining != 1 {
		t.Fatalf("Remaining = %d, want 1", s.Grant.Remaining)
	}
	var used *grantUsedPayload
	for _, e := range evs {
		if e.name == EventGrantUsed {
			p := e.data.(grantUsedPayload)
			used = &p
		}
	}
	if used == nil || used.PlanID != "ap_plan" || used.Tool != "site.create" || used.Remaining != 1 {
		t.Fatalf("grant_used = %+v", used)
	}
}

func TestGrantNeverCoversDestructiveOrExhaustedOrExpired(t *testing.T) {
	r, _, inv := newGrantRunner(t)
	s := &Session{ID: "sess_grant2", AccessMode: "full", ApprovalMode: "plan"}
	s.Grant = &Grant{PlanID: "ap_plan", Owners: map[string]bool{"site": true},
		Remaining: 2, Expires: r.timeNow().Add(time.Minute)}

	// A destructive call is never auto-allowed.
	pending, _ := runCall(t, r, s, "site.delete", `{"id":"x"}`)
	if !pending || s.Pending == nil || inv.count() != 0 {
		t.Fatal("destructive call was auto-allowed or invoked by grant")
	}
	s.Pending = nil

	// Remaining exhausted restores the popup.
	s.Grant.Remaining = 0
	pending, _ = runCall(t, r, s, "site.create", `{"domains":["b.example.com"]}`)
	if !pending || s.Pending == nil {
		t.Fatal("exhausted grant did not restore approval")
	}
	s.Pending = nil

	// Expired grant restores the popup.
	s.Grant.Remaining = 5
	s.Grant.Expires = r.timeNow().Add(-time.Second)
	pending, _ = runCall(t, r, s, "site.create", `{"domains":["c.example.com"]}`)
	if !pending || s.Pending == nil {
		t.Fatal("expired grant did not restore approval")
	}
	s.Pending = nil

	// Owner outside the grant is not covered even with slots left.
	s.Grant.Expires = r.timeNow().Add(time.Minute)
	pending, _ = runCall(t, r, s, "docker.restart", `{"id":"x"}`)
	if !pending || s.Pending == nil {
		t.Fatal("docker call was covered by a site-only grant")
	}
}

func TestEstablishGrantEventAndDestructiveSkip(t *testing.T) {
	reg := modeRegistry(t, "site", tool.Resources{Roots: []string{"$managed"}},
		pathToolNamed("site.create", tool.RiskWrite),
		pathToolNamed("site.delete", tool.RiskDestructive))
	appr, inv := &modeApprovals{}, &modeInvoker{}
	r := modeRunner(reg, policy.New(policy.Options{DataDir: t.TempDir()}), appr, inv)
	s := &Session{ID: "sess_est", AccessMode: "workspace"}
	emit, evs := capture()
	r.establishGrant(context.Background(), s, &Pending{ApprovalID: "ap_plan", Tool: "site.create"}, emit)
	if s.Grant == nil || s.Grant.PlanID != "ap_plan" || !s.Grant.Owners["site"] ||
		s.Grant.Remaining != minInt(DefaultLimits().PerTurn, 20)-1 ||
		!s.Grant.Expires.After(r.timeNow()) {
		t.Fatalf("grant = %+v", s.Grant)
	}
	var gp *grantPayload
	for _, e := range *evs {
		if e.name == EventGrant {
			p := e.data.(grantPayload)
			gp = &p
		}
	}
	if gp == nil || gp.PlanID != "ap_plan" || gp.Remaining != s.Grant.Remaining ||
		gp.Mode != "workspace" || len(gp.Owners) != 1 || gp.Owners[0] != "site" {
		t.Fatalf("grant event = %+v", gp)
	}

	s2 := &Session{ID: "sess_est2", AccessMode: "full"}
	emit2, _ := capture()
	r.establishGrant(context.Background(), s2, &Pending{ApprovalID: "ap_del", Tool: "site.delete"}, emit2)
	if s2.Grant != nil {
		t.Fatalf("destructive approval established a grant: %+v", s2.Grant)
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
