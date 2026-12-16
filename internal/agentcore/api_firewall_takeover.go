package agentcore

// P13 system takeover HTTP surface. Preview is a read-shaped POST and spends no
// approval token; apply is destructive, requires the typed "TAKE OVER <target>"
// phrase and reaches the host only through internal/firewallrules.

import (
	"encoding/json"
	"net/http"
	"strings"

	"saopanel/internal/firewallrules"
	"saopanel/pkg/agentapi"
)

const (
	apiPathFirewallTakeover        = "/v1/firewall/takeover"
	apiPathFirewallTakeoverPreview = "/v1/firewall/takeover/preview"
	apiToolFirewallTakeover        = "firewall.takeover"
)

func init() {
	writeToolMethod[apiToolFirewallTakeover] = http.MethodPost
}

// routeFirewallTakeover owns the two exact paths. The route table calls it from
// routeFirewallOperations.
func (s *APIServer) routeFirewallTakeover(w http.ResponseWriter, r *http.Request, rid string) bool {
	switch r.URL.Path {
	case apiPathFirewallTakeoverPreview:
		if !requirePOST(w, r, rid) {
			return true
		}
		s.handleFirewallTakeoverPreview(w, r, rid)
		return true
	case apiPathFirewallTakeover:
		s.runWrite(w, r, apiToolFirewallTakeover, rid, s.handleFirewallTakeover)
		return true
	}
	return false
}

func (s *APIServer) handleFirewallTakeoverPreview(w http.ResponseWriter, r *http.Request, rid string) {
	svc, ok := s.firewallRulesServiceOr503(w, rid)
	if !ok {
		return
	}
	var req firewallrules.TakeoverRequest
	if !decodeSecurityJSON(w, r, rid, &req) {
		return
	}
	res, err := svc.PreviewTakeover(r.Context(), req)
	if err != nil {
		writeFirewallRulesError(w, err, rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

func (s *APIServer) handleFirewallTakeover(w http.ResponseWriter, r *http.Request, rid string) {
	svc, ok := s.firewallRulesServiceOr503(w, rid)
	if !ok {
		return
	}
	var req firewallrules.TakeoverRequest
	if !decodeSecurityJSON(w, r, rid, &req) {
		return
	}
	res, err := svc.Takeover(r.Context(), req)
	if err != nil {
		s.emitActionAudit(r, "firewall.takeover", apiToolFirewallTakeover, req.Target,
			map[string]any{"ok": false, "rollback": res.Rollback})
		writeFirewallRulesError(w, err, rid)
		return
	}
	s.emitActionAudit(r, "firewall.takeover", apiToolFirewallTakeover, res.Target,
		map[string]any{"mode": res.Mode, "changed": res.Changed,
			"created": len(res.Created), "snapshots": res.SnapshotTotalBytes,
			"persisted": res.Persist.Saved})
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

// requireFirewallTakeoverConfirm is the dynamic §4.7 confirm: the phrase names
// the target in the body, and the target must be one of the closed five. It runs
// before the approval token is consumed.
func requireFirewallTakeoverConfirm(w http.ResponseWriter, r *http.Request,
	body []byte, rid string) bool {
	var payload struct {
		Target  *string `json:"target"`
		Confirm *string `json:"confirm"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.Target == nil {
		return writeConfirmError(w, rid, "confirm_required",
			"a takeover must name its target before the typed phrase")
	}
	target := strings.ToLower(strings.TrimSpace(*payload.Target))
	if !firewallrules.ValidTakeoverTarget(target) {
		return writeConfirmError(w, rid, "confirm_mismatch",
			"confirm must name ufw, iptables, ip6tables, firewalld or nftables")
	}
	phrase := firewallrules.TakeoverPhrase(target)
	if payload.Confirm == nil || strings.TrimSpace(*payload.Confirm) != phrase {
		return writeConfirmError(w, rid, "confirm_mismatch", "confirm must be "+phrase)
	}
	return true
}
