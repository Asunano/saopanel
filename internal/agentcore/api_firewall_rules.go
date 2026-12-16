package agentcore

// P13-2: the firewall rule CRUD write surface under /v1/firewall. The read-only
// inventory and the static capabilities signal live beside it. Every mutation
// is a fixed JSON body or a path id, spends an approval token, and reaches the
// host only through internal/firewallrules' fixed-argv allowlist.
//
// What this surface deliberately cannot express: flush, reset, chain deletion,
// default policy changes, Docker chains, arbitrary nft tables or firewalld
// zones. The request shape has no chain, argv, shell or rule-number field at
// all; firewalld writes a dedicated policy and nftables writes its own table.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"saopanel/internal/firewallrules"
	"saopanel/pkg/agentapi"
)

const (
	apiPathFirewallCapabilities = "/v1/firewall/capabilities"
	apiPathFirewallRules        = "/v1/firewall/rules"
	apiPathFirewallForwards     = "/v1/firewall/forwards"
	apiPathFirewallPersist      = "/v1/firewall/persist"

	apiToolFirewallRuleAdd       = "firewall.rule.add"
	apiToolFirewallRuleDelete    = "firewall.rule.delete"
	apiToolFirewallForwardAdd    = "firewall.forward.add"
	apiToolFirewallForwardDelete = "firewall.forward.delete"
	apiToolFirewallPersist       = "firewall.persist"

	// codeFirewallRulesUnavailable is the fail-closed answer when the write
	// service was not wired; a host failure has its own footer codes.
	codeFirewallRulesUnavailable = "firewall_unavailable"
)

// firewallRulesService is the HTTP-facing subset; tests inject a fake.
type firewallRulesService interface {
	AddRule(context.Context, firewallrules.AddRuleRequest) (firewallrules.AddRuleResult, error)
	DeleteRule(context.Context, string) (firewallrules.DeleteResult, error)
	AddForward(context.Context, firewallrules.AddForwardRequest) (firewallrules.AddForwardResult, error)
	DeleteForward(context.Context, string) (firewallrules.DeleteResult, error)
	Persist(context.Context, firewallrules.PersistRequest) (firewallrules.PersistResponse, error)
	Enable(context.Context, firewallrules.ToggleRequest) (firewallrules.ToggleResult, error)
	Disable(context.Context, firewallrules.ToggleRequest) (firewallrules.ToggleResult, error)
	Ping(context.Context, firewallrules.PingRequest) (firewallrules.PingResult, error)
	SwitchBackend(context.Context, firewallrules.BackendSwitchRequest) (firewallrules.BackendSwitchResult, error)
	PersistStatus(context.Context) (firewallrules.PersistStatusResponse, error)
	PreviewImport(context.Context, firewallrules.ImportRequest) (firewallrules.ImportPreviewResult, error)
	ApplyImport(context.Context, firewallrules.ImportRequest) (firewallrules.ImportResult, error)
	PreviewTakeover(context.Context, firewallrules.TakeoverRequest) (firewallrules.TakeoverPreviewResult, error)
	Takeover(context.Context, firewallrules.TakeoverRequest) (firewallrules.TakeoverResult, error)
}

func init() {
	writeToolMethod[apiToolFirewallRuleAdd] = http.MethodPost
	writeToolMethod[apiToolFirewallRuleDelete] = http.MethodDelete
	writeToolMethod[apiToolFirewallForwardAdd] = http.MethodPost
	writeToolMethod[apiToolFirewallForwardDelete] = http.MethodDelete
	writeToolMethod[apiToolFirewallPersist] = http.MethodPost
}

// routeFirewallRules owns every /v1/firewall path except the inventory, which
// the inventory file keeps. Unknown deeper paths stay 404 so they cannot fall
// into another surface's handler.
func (s *APIServer) routeFirewallRules(w http.ResponseWriter, r *http.Request, rid string) bool {
	p := r.URL.Path
	switch {
	case p == apiPathFirewallCapabilities:
		if !requireGET(w, r, rid) {
			return true
		}
		writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
			OK: true, Data: s.firewallCapabilities(), RequestID: rid})
		return true
	case p == apiPathFirewallRules:
		s.runWrite(w, r, apiToolFirewallRuleAdd, rid, s.handleFirewallRuleAdd)
		return true
	case strings.HasPrefix(p, apiPathFirewallRules+"/"):
		s.runWrite(w, r, apiToolFirewallRuleDelete, rid, s.handleFirewallRuleDelete)
		return true
	case p == apiPathFirewallForwards:
		s.runWrite(w, r, apiToolFirewallForwardAdd, rid, s.handleFirewallForwardAdd)
		return true
	case strings.HasPrefix(p, apiPathFirewallForwards+"/"):
		s.runWrite(w, r, apiToolFirewallForwardDelete, rid, s.handleFirewallForwardDelete)
		return true
	}
	return s.routeFirewallOperations(w, r, rid)
}

// firewallRulesServiceOr503 returns the wired service or answers 503.
func (s *APIServer) firewallRulesServiceOr503(w http.ResponseWriter, rid string) (firewallRulesService, bool) {
	if s.firewallRules == nil {
		writeAPIError(w, http.StatusServiceUnavailable, codeFirewallRulesUnavailable,
			"the firewall rule service is not wired", rid)
		return nil, false
	}
	return s.firewallRules, true
}

func (s *APIServer) handleFirewallRuleAdd(w http.ResponseWriter, r *http.Request, rid string) {
	svc, ok := s.firewallRulesServiceOr503(w, rid)
	if !ok {
		return
	}
	var req firewallrules.AddRuleRequest
	if !decodeSecurityJSON(w, r, rid, &req) {
		return
	}
	res, err := svc.AddRule(r.Context(), req)
	if err != nil {
		writeFirewallRulesError(w, err, rid)
		return
	}
	s.emitActionAudit(r, "firewall.rule.add", apiToolFirewallRuleAdd, res.ID, map[string]any{
		"backend": res.Backend, "count": res.Count, "marker": res.Marker,
	})
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

func (s *APIServer) handleFirewallRuleDelete(w http.ResponseWriter, r *http.Request, rid string) {
	svc, ok := s.firewallRulesServiceOr503(w, rid)
	if !ok {
		return
	}
	id, ok := firewallPathID(r, apiPathFirewallRules+"/")
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
		return
	}
	res, err := svc.DeleteRule(r.Context(), id)
	if err != nil {
		writeFirewallRulesError(w, err, rid)
		return
	}
	s.emitActionAudit(r, "firewall.rule.delete", apiToolFirewallRuleDelete, id, map[string]any{
		"deleted": res.Deleted, "backends": res.Backends,
	})
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

func (s *APIServer) handleFirewallForwardAdd(w http.ResponseWriter, r *http.Request, rid string) {
	svc, ok := s.firewallRulesServiceOr503(w, rid)
	if !ok {
		return
	}
	var req firewallrules.AddForwardRequest
	if !decodeSecurityJSON(w, r, rid, &req) {
		return
	}
	res, err := svc.AddForward(r.Context(), req)
	if err != nil {
		writeFirewallRulesError(w, err, rid)
		return
	}
	s.emitActionAudit(r, "firewall.forward.add", apiToolFirewallForwardAdd, res.ID, map[string]any{
		"backend": res.Backend, "public_port": res.PublicPort,
		"destination": res.DestinationIP, "count": res.Count,
	})
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

func (s *APIServer) handleFirewallForwardDelete(w http.ResponseWriter, r *http.Request, rid string) {
	svc, ok := s.firewallRulesServiceOr503(w, rid)
	if !ok {
		return
	}
	id, ok := firewallPathID(r, apiPathFirewallForwards+"/")
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
		return
	}
	res, err := svc.DeleteForward(r.Context(), id)
	if err != nil {
		writeFirewallRulesError(w, err, rid)
		return
	}
	s.emitActionAudit(r, "firewall.forward.delete", apiToolFirewallForwardDelete, id,
		map[string]any{"deleted": res.Deleted, "backends": res.Backends})
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

func (s *APIServer) handleFirewallPersist(w http.ResponseWriter, r *http.Request, rid string) {
	svc, ok := s.firewallRulesServiceOr503(w, rid)
	if !ok {
		return
	}
	var req firewallrules.PersistRequest
	if !decodeSecurityJSON(w, r, rid, &req) {
		return
	}
	res, err := svc.Persist(r.Context(), req)
	if err != nil {
		writeFirewallRulesError(w, err, rid)
		return
	}
	s.emitActionAudit(r, "firewall.persist", apiToolFirewallPersist, res.Backend,
		map[string]any{"saved": res.Persist.Saved, "tool": res.Persist.Tool})
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

// firewallPathID reads the single 16-hex id after prefix. An escaped slash, a
// dot segment or any other shape is not found, never a path traversal.
func firewallPathID(r *http.Request, prefix string) (string, bool) {
	escaped := r.URL.EscapedPath()
	if !strings.HasPrefix(escaped, prefix) {
		return "", false
	}
	segment := strings.TrimPrefix(escaped, prefix)
	if segment == "" || strings.Contains(segment, "/") {
		return "", false
	}
	id, err := url.PathUnescape(segment)
	if err != nil || !firewallrules.ValidID(id) {
		return "", false
	}
	return id, true
}

func writeFirewallRulesError(w http.ResponseWriter, err error, rid string) {
	code, msg := codeFirewallRulesUnavailable, err.Error()
	var coded interface{ Code() string }
	if errors.As(err, &coded) {
		code = coded.Code()
	}
	status := http.StatusInternalServerError
	switch code {
	case firewallrules.CodeArgsInvalid, firewallrules.CodeUnsupported,
		firewallrules.CodeGuardFailed, firewallrules.CodeImportInvalid,
		firewallrules.CodeTargetRequired:
		status = http.StatusUnprocessableEntity
	case firewallrules.CodeExists, firewallrules.CodeApplyFailed,
		firewallrules.CodeTakeoverFailed:
		status = http.StatusConflict
	case firewallrules.CodeNotFound:
		status = http.StatusNotFound
	case firewallrules.CodeInspectFailed, firewallrules.CodeUnavailable,
		firewallrules.CodePersistFailed, firewallrules.CodeSnapshotFailed:
		status = http.StatusServiceUnavailable
	case firewallrules.CodeStateFailed:
		status = http.StatusInternalServerError
	}
	writeAPIError(w, status, code, msg, rid)
}

// requireFirewallDeleteConfirm is the §4.7 confirm of the two DELETE routes:
// the id travels in the path and repeats in the query's confirm, because a
// DELETE carries no body. A wrong target is detected before the token is spent.
func requireFirewallDeleteConfirm(w http.ResponseWriter, r *http.Request,
	prefix, rid string) bool {
	id, ok := firewallPathID(r, prefix)
	if !ok {
		return writeConfirmError(w, rid, "confirm_required",
			"this destructive call has no valid target id to confirm")
	}
	confirm := strings.TrimSpace(r.URL.Query().Get("confirm"))
	switch {
	case confirm == "":
		return writeConfirmError(w, rid, "confirm_required",
			"deleting a firewall rule must repeat its id in the query's confirm")
	case confirm != id:
		return writeConfirmError(w, rid, "confirm_mismatch",
			"confirm does not name the rule this call deletes")
	}
	return true
}
