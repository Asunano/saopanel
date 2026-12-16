package agentcore

// P4a-9 approval tests: the firewall schedule and the SSH apply are real tokens
// in the fixture gate, not a DisableApproval shortcut, while the firewall plan,
// the SSH dry-run and the firewall undo need none.

import (
	"net/http"
	"slices"
	"testing"

	"saopanel/pkg/approvaltoken"
	"saopanel/pkg/protocol"
)

func TestAPISecuritySSHApproval(t *testing.T) {
	fx := newApprovalFixture(t)
	ssh := &apiSSHService{result: protocol.SSHHardenResult{
		Available: true, Hostname: "host", Changed: true, Reloaded: true,
	}}
	fx.s.security = securityServices{ssh: ssh}

	applyBody := jsonBytes(t, protocol.SSHHardenRequest{
		Port: 2222, DisableRoot: true, DisablePassword: true, AdminUser: "deploy",
	})
	wantAPIError(t, fx.do(t, http.MethodPost, apiPathSecuritySSH, applyBody, ""),
		http.StatusForbidden, codeApprovalRequired)
	if len(ssh.calls) != 0 {
		t.Fatalf("unapproved apply reached the manager: %+v", ssh.calls)
	}

	// The dry-run is a read: no token, no consumed row, and it returns a plan.
	dryRun := jsonBytes(t, protocol.SSHHardenRequest{DryRun: true, Port: 2222})
	rec := fx.do(t, http.MethodPost, apiPathSecuritySSH, dryRun, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("dry-run status = %d (%s)", rec.Code, rec.Body)
	}
	if len(ssh.calls) != 1 || !ssh.calls[0].DryRun {
		t.Fatalf("dry-run calls = %+v", ssh.calls)
	}
	if n := fx.consumedCount(t); n != 0 {
		t.Fatalf("dry-run consumed %d approvals, want 0", n)
	}

	token := fx.mint(t, apiToolSecuritySSHHarden, http.MethodPost, apiPathSecuritySSH, applyBody, nil)
	rec = fx.do(t, http.MethodPost, apiPathSecuritySSH, applyBody, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("approved apply status = %d (%s)", rec.Code, rec.Body)
	}
	if len(ssh.calls) != 2 || ssh.calls[1].DryRun || ssh.calls[1].AdminUser != "deploy" {
		t.Fatalf("apply calls = %+v", ssh.calls)
	}
	row := fx.lastConsumed(t)
	if row.tool != apiToolSecuritySSHHarden || row.node != approvalTestNode {
		t.Fatalf("consumed row = %+v", row)
	}

	// A token minted for the SSH tool cannot approve the firewall write.
	crossTool := fx.mint(t, apiToolSecurityFirewallApply, http.MethodPost, apiPathSecuritySSH, applyBody, nil)
	wantAPIError(t, fx.do(t, http.MethodPost, apiPathSecuritySSH, applyBody, crossTool),
		http.StatusForbidden, codeApprovalToolMismatch)

	// Both writes are risk=write; a destructive token must be rejected.
	destructive := func(c *approvaltoken.Claims) { c.Risk = apiApprovalRiskDestructive }
	wrongRisk := fx.mint(t, apiToolSecuritySSHHarden, http.MethodPost, apiPathSecuritySSH, applyBody, destructive)
	wantAPIError(t, fx.do(t, http.MethodPost, apiPathSecuritySSH, applyBody, wrongRisk),
		http.StatusForbidden, codeApprovalRiskMismatch)
	if len(ssh.calls) != 2 {
		t.Fatalf("rejected applies reached the manager: %+v", ssh.calls)
	}
}

func TestAPISecurityFirewallScheduleApproval(t *testing.T) {
	fx := newApprovalFixture(t)
	fw := &apiFirewallService{scheduleResult: protocol.FirewallResult{
		Available: true, Hostname: "host", Backend: "ufw",
		Change: &protocol.FirewallChange{ID: "fedcba9876543210",
			Status: protocol.FirewallStatusPending, Rule: *securityRule()},
	}}
	fx.s.security = securityServices{firewall: fw}

	body := jsonBytes(t, protocol.FirewallRequest{Rule: securityRule(), GuardPorts: []int{22}})
	wantAPIError(t, fx.do(t, http.MethodPost, apiPathSecurityFirewallChanges, body, ""),
		http.StatusForbidden, codeApprovalRequired)
	if fw.scheduleCalls != 0 {
		t.Fatalf("unapproved schedule reached the manager: %d calls", fw.scheduleCalls)
	}

	token := fx.mint(t, apiToolSecurityFirewallApply, http.MethodPost,
		apiPathSecurityFirewallChanges, body, nil)
	rec := fx.do(t, http.MethodPost, apiPathSecurityFirewallChanges, body, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("approved schedule status = %d (%s)", rec.Code, rec.Body)
	}
	if fw.scheduleCalls != 1 || fw.scheduleReq.Rule == nil ||
		fw.scheduleReq.Rule.ID != securityRule().ID ||
		!slices.Equal(fw.scheduleReq.GuardPorts, []int{22}) {
		t.Fatalf("schedule calls = %d, request = %+v", fw.scheduleCalls, fw.scheduleReq)
	}
	if row := fx.lastConsumed(t); row.tool != apiToolSecurityFirewallApply {
		t.Fatalf("consumed row = %+v", row)
	}

	destructive := func(c *approvaltoken.Claims) { c.Risk = apiApprovalRiskDestructive }
	wrongRisk := fx.mint(t, apiToolSecurityFirewallApply, http.MethodPost,
		apiPathSecurityFirewallChanges, body, destructive)
	wantAPIError(t, fx.do(t, http.MethodPost, apiPathSecurityFirewallChanges, body, wrongRisk),
		http.StatusForbidden, codeApprovalRiskMismatch)
	if fw.scheduleCalls != 1 {
		t.Fatalf("wrong-risk schedule reached the manager: %d calls", fw.scheduleCalls)
	}
}

func TestAPISecurityApprovalFreeRoutes(t *testing.T) {
	fx := newApprovalFixture(t)
	fw := &apiFirewallService{
		inspectResult: protocol.FirewallResult{Available: true, Hostname: "host"},
		planResult:    protocol.FirewallResult{Available: true, Hostname: "host"},
		undoResult: protocol.FirewallResult{Available: true, Hostname: "host",
			Change: &protocol.FirewallChange{ID: "fedcba9876543210",
				Status: protocol.FirewallStatusCancelled, Rule: *securityRule()}},
	}
	fx.s.security = securityServices{firewall: fw}

	rec := fx.do(t, http.MethodGet, apiPathSecurityFirewall, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("inspect status = %d (%s)", rec.Code, rec.Body)
	}
	body := jsonBytes(t, protocol.FirewallRequest{Rule: securityRule()})
	if rec := fx.do(t, http.MethodPost, apiPathSecurityFirewallPlan, body, ""); rec.Code != http.StatusOK {
		t.Fatalf("plan status = %d (%s)", rec.Code, rec.Body)
	}
	rec = fx.do(t, http.MethodPost, securityChangeURL("fedcba9876543210", "undo"), nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("undo status = %d (%s)", rec.Code, rec.Body)
	}
	if n := fx.consumedCount(t); n != 0 {
		t.Fatalf("approval-free routes consumed %d tokens, want 0", n)
	}
	if fw.undoCalls != 1 || fw.undoID != "fedcba9876543210" {
		t.Fatalf("undo calls = %d, id = %q", fw.undoCalls, fw.undoID)
	}
}

func TestAPISecurityApprovalTools(t *testing.T) {
	if apiToolSecurityFirewallApply != "security.firewall.apply" {
		t.Fatalf("firewall tool = %q", apiToolSecurityFirewallApply)
	}
	if apiToolSecuritySSHHarden != "security.ssh.harden" {
		t.Fatalf("ssh tool = %q", apiToolSecuritySSHHarden)
	}
	for _, tool := range []string{apiToolSecurityFirewallApply, apiToolSecuritySSHHarden} {
		if toolRisk(tool) != apiApprovalRiskWrite {
			t.Fatalf("%s risk = %q, want write", tool, toolRisk(tool))
		}
		if writeToolMethod[tool] != http.MethodPost {
			t.Fatalf("%s method = %q, want POST", tool, writeToolMethod[tool])
		}
	}
}
