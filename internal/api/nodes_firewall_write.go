package api

// P13-2/P13-3/P13-4 panel BFF for the firewall. The read half is the generic
// agent read proxy ("firewall" in agentReadKinds); this file owns the exact
// write allowlist and the three POST routes with read semantics.
//
// Every mutation is admin-only and spends a signed approval token minted here;
// the browser never supplies X-Approval-Token. DELETE repeats its path id in the
// query's confirm, and the typed-confirm operations repeat a phrase in the body.

import (
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"saopanel/internal/bff"
	"saopanel/internal/firewallrules"
)

const (
	agentFirewallBase         = "/v1/firewall"
	agentFirewallRules        = agentFirewallBase + "/rules"
	agentFirewallForwards     = agentFirewallBase + "/forwards"
	agentFirewallPersist      = agentFirewallBase + "/persist"
	agentFirewallEnable       = agentFirewallBase + "/enable"
	agentFirewallDisable      = agentFirewallBase + "/disable"
	agentFirewallPing         = agentFirewallBase + "/ping"
	agentFirewallBackend      = agentFirewallBase + "/backend/switch"
	agentFirewallImport       = agentFirewallBase + "/import"
	agentFirewallImportView   = agentFirewallBase + "/import/preview"
	agentFirewallScan         = agentFirewallBase + "/scan"
	agentFirewallSync         = agentFirewallBase + "/sync"
	agentFirewallTakeover     = agentFirewallBase + "/takeover"
	agentFirewallTakeoverView = agentFirewallBase + "/takeover/preview"

	agentFirewallRuleAddTool  = "firewall.rule.add"
	agentFirewallRuleDelTool  = "firewall.rule.delete"
	agentFirewallFwdAddTool   = "firewall.forward.add"
	agentFirewallFwdDelTool   = "firewall.forward.delete"
	agentFirewallPersistTool  = "firewall.persist"
	agentFirewallEnableTool   = "firewall.enable"
	agentFirewallDisableTool  = "firewall.disable"
	agentFirewallPingTool     = "firewall.ping"
	agentFirewallBackendTool  = "firewall.backend.switch"
	agentFirewallImportTool   = "firewall.import"
	agentFirewallTakeoverTool = "firewall.takeover"
)

// agentFirewallWrite is one allowed mutation. A delete is destructive, so the
// approval token names the destructive class the agent's route declares.
func agentFirewallWrite(tool, risk string) agentJSONWrite {
	return agentJSONWrite{tool: tool, risk: risk, approval: true,
		timeout: 60 * time.Second}
}

// handleAgentFirewallWrite proxies one firewall mutation after the admin gate.
// The three read-semantics POSTs are proxied first, without approval: they
// change nothing, so only authentication (already applied by the router) is
// required.
func (o Options) handleAgentFirewallWrite(w http.ResponseWriter, r *http.Request) {
	if agentPath, ok := firewallReadPostPath(r); ok {
		if agentPath == agentFirewallTakeoverView && !o.normalizeFirewallTakeoverReadBody(w, r) {
			return
		}
		o.handleAgentSiteReadPost(w, r, agentPath)
		return
	}
	if !o.adminOK(w, r) {
		return
	}
	agentPath, route, ok := agentFirewallWritePath(r)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only the documented firewall write endpoints are proxied")
		return
	}
	o.proxyAgentJSONWrite(w, r, agentPath, route)
}

// firewallReadPostPath recognizes scan, sync and import preview. They use POST
// because the answer depends on live host state, not because they write.
func firewallReadPostPath(r *http.Request) (string, bool) {
	if r.Method != http.MethodPost {
		return "", false
	}
	rest := chi.URLParam(r, "*")
	if rest == "" {
		return "", false
	}
	agentPath := agentFirewallBase + "/" + rest
	switch agentPath {
	case agentFirewallScan, agentFirewallSync, agentFirewallImportView,
		agentFirewallTakeoverView:
		return agentPath, true
	}
	return "", false
}

func agentFirewallWritePath(r *http.Request) (string, agentJSONWrite, bool) {
	rest := chi.URLParam(r, "*")
	if rest == "" {
		return "", agentJSONWrite{}, false
	}
	agentPath := agentFirewallBase + "/" + rest
	switch agentPath {
	case agentFirewallRules:
		return agentPath, agentFirewallWrite(agentFirewallRuleAddTool,
			bff.ApprovalRiskWrite), r.Method == http.MethodPost
	case agentFirewallForwards:
		return agentPath, agentFirewallWrite(agentFirewallFwdAddTool,
			bff.ApprovalRiskWrite), r.Method == http.MethodPost
	case agentFirewallPersist:
		return agentPath, agentFirewallWrite(agentFirewallPersistTool,
			bff.ApprovalRiskWrite), r.Method == http.MethodPost
	case agentFirewallEnable:
		route := agentFirewallWrite(agentFirewallEnableTool, bff.ApprovalRiskDestructive)
		route.normalize = normalizeFirewallEnableBody
		return agentPath, route, r.Method == http.MethodPost
	case agentFirewallDisable:
		return agentPath, agentFirewallWrite(agentFirewallDisableTool,
			bff.ApprovalRiskDestructive), r.Method == http.MethodPost
	case agentFirewallPing:
		return agentPath, agentFirewallWrite(agentFirewallPingTool,
			bff.ApprovalRiskWrite), r.Method == http.MethodPost
	case agentFirewallBackend:
		return agentPath, agentFirewallWrite(agentFirewallBackendTool,
			bff.ApprovalRiskWrite), r.Method == http.MethodPost
	case agentFirewallImport:
		return agentPath, agentFirewallWrite(agentFirewallImportTool,
			bff.ApprovalRiskDestructive), r.Method == http.MethodPost
	case agentFirewallTakeover:
		route := agentFirewallWrite(agentFirewallTakeoverTool,
			bff.ApprovalRiskDestructive)
		route.normalize = normalizeFirewallTakeoverBody
		return agentPath, route, r.Method == http.MethodPost
	}
	if id, ok := firewallWriteID(agentPath, agentFirewallRules); ok {
		return agentFirewallRules + "/" + id,
			agentFirewallWrite(agentFirewallRuleDelTool, bff.ApprovalRiskDestructive),
			r.Method == http.MethodDelete
	}
	if id, ok := firewallWriteID(agentPath, agentFirewallForwards); ok {
		return agentFirewallForwards + "/" + id,
			agentFirewallWrite(agentFirewallFwdDelTool, bff.ApprovalRiskDestructive),
			r.Method == http.MethodDelete
	}
	return "", agentJSONWrite{}, false
}

// firewallWriteID validates one 16-hex segment after prefix. A decoded slash or
// another shape is refused, so the agent path cannot carry a second segment.
func firewallWriteID(agentPath, prefix string) (string, bool) {
	if !strings.HasPrefix(agentPath, prefix+"/") {
		return "", false
	}
	id := strings.TrimPrefix(agentPath, prefix+"/")
	if strings.Contains(id, "/") || !firewallrules.ValidID(id) {
		return "", false
	}
	return id, true
}
