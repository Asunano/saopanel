package loop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/policy"
	"saopanel/pkg/tool"
)

func noGrantRegistry(t *testing.T) (*Runner, *modeApprovals, *modeInvoker) {
	t.Helper()
	run := tool.Tool{
		Name: "cmd.run", Risk: tool.RiskWrite, NoGrant: true,
		Call: func(context.Context, json.RawMessage) (any, error) {
			return map[string]any{"ok": true}, nil
		},
	}
	reg := modeRegistry(t, "cmd", tool.Resources{},
		pathToolNamed("cmd.diag", tool.RiskRead), run)
	appr, inv := &modeApprovals{}, &modeInvoker{}
	r := modeRunner(reg, policy.New(policy.Options{DataDir: t.TempDir()}), appr, inv)
	return r, appr, inv
}

func cmdGrantSession(r *Runner) *Session {
	s := &Session{ID: "sess_cmd_grant", AccessMode: "full", ApprovalMode: "plan"}
	s.Grant = &Grant{PlanID: "ap_plan", Owners: map[string]bool{"cmd": true},
		Remaining: 5, Expires: r.timeNow().Add(time.Minute)}
	return s
}

func containsName(list []string, name string) bool {
	for _, v := range list {
		if v == name {
			return true
		}
	}
	return false
}

func TestGrantToolsExcludeNoGrantTool(t *testing.T) {
	r, _, _ := noGrantRegistry(t)
	for _, got := range [][]string{
		r.grantTools(map[string]bool{"cmd": true}),
		r.ownerTools("cmd"),
	} {
		if containsName(got, "cmd.run") {
			t.Fatalf("grant tool list includes cmd.run: %v", got)
		}
		if !containsName(got, "cmd.diag") {
			t.Fatalf("grant tool list dropped cmd.diag: %v", got)
		}
	}
}

func TestNoGrantToolStillNeedsPerCallApprovalUnderGrant(t *testing.T) {
	r, appr, inv := noGrantRegistry(t)
	s := cmdGrantSession(r)
	pending, evs := runCall(t, r, s, "cmd.run", `{"command":"/bin/echo"}`)
	if !pending || s.Pending == nil {
		t.Fatal("cmd.run was auto-allowed by a grant covering its owner")
	}
	if inv.count() != 0 {
		t.Fatalf("cmd.run ran without approval: inv=%d", inv.count())
	}
	if len(appr.created) != 1 || len(appr.approved) != 0 {
		t.Fatalf("cmd.run approval created=%d approved=%d, want 1/0",
			len(appr.created), len(appr.approved))
	}
	for _, e := range evs {
		if e.name != EventApproval {
			continue
		}
		p := e.data.(approvalPayload)
		if p.Tool != "cmd.run" {
			t.Fatalf("approval tool = %q, want cmd.run", p.Tool)
		}
		if p.Plan != nil && containsName(p.Plan.Tools, "cmd.run") {
			t.Fatalf("approval plan lists cmd.run: %v", p.Plan.Tools)
		}
	}
}

func TestCmdDiagReadStaysAvailableUnderGrant(t *testing.T) {
	r, appr, inv := noGrantRegistry(t)
	s := cmdGrantSession(r)
	pending, evs := runCall(t, r, s, "cmd.diag", `{"command":"uptime"}`)
	if pending || s.Pending != nil {
		t.Fatal("read-only cmd.diag asked for approval")
	}
	if inv.count() != 1 || inv.last().Tool != "cmd.diag" {
		t.Fatalf("cmd.diag invoke count=%d last=%+v", inv.count(), inv.last())
	}
	if len(appr.created) != 0 {
		t.Fatalf("cmd.diag created approvals: %d", len(appr.created))
	}
	if resultSummary(t, evs) == "" {
		t.Fatal("cmd.diag produced no tool result")
	}
}

func TestCmdRunDeniedInWorkspaceMode(t *testing.T) {
	r, appr, inv := noGrantRegistry(t)
	s := &Session{ID: "sess_cmd_ws", AccessMode: "workspace", ApprovalMode: "plan"}
	_, evs := runCall(t, r, s, "cmd.run", `{"command":"/bin/echo"}`)
	if got := resultSummary(t, evs); !strings.Contains(got, CodeModeWorkspaceDenied) {
		t.Fatalf("cmd.run workspace result = %q, want %s", got, CodeModeWorkspaceDenied)
	}
	if len(appr.created) != 0 || inv.count() != 0 {
		t.Fatalf("workspace cmd.run approval=%d invoke=%d", len(appr.created), inv.count())
	}
}
