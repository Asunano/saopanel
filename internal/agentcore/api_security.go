package agentcore

// P4a-9: the HTTP surface of host security — the firewall manager and the SSH
// hardening manager (docs/design/agent-api.md §9.11).
//
// Served here: GET /v1/security/firewall (inspect), POST .../plan (dry-run),
// POST .../changes (schedule), GET .../changes/{id}, POST .../changes/{id}/undo
// and POST /v1/security/ssh (dry-run or apply). Execution stays in the fixed
// sec.firewall / sec.ssh.harden backends (firewall_tool.go, ssh_tool.go); this
// file injects the services, validates the shape, routes the writes through
// runWrite and maps codes. The plan, dry-run and undo run outside runWrite;
// scheduling and SSH apply verify a token (write risk: neither deletes).

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

const (
	apiPathSecurityFirewall        = "/v1/security/firewall"
	apiPathSecurityFirewallPlan    = "/v1/security/firewall/plan"
	apiPathSecurityFirewallChanges = "/v1/security/firewall/changes"
	apiPathSecuritySSH             = "/v1/security/ssh"

	// securityJSONBodyMaxBytes bounds every security body; it is far below the
	// 1 MiB request bound, so an oversized body fails here, not in a backend.
	securityJSONBodyMaxBytes = 64 << 10

	// codeSecurityUnavailable is the fail-closed answer when the server has no
	// firewall or SSH manager. codeSecurityError is the stable fallback for an
	// uncoded backend failure, and codeSecurityTimeout is the generic §5.4
	// timeout code shared with the other P4a surfaces.
	codeSecurityUnavailable = "security_unavailable"
	codeSecurityError       = "security_error"
	codeSecurityTimeout     = "timeout"

	// apiToolSecurityFirewallUndo is audit-only: undo is the stop-loss
	// exception and carries no approval token.
	apiToolSecurityFirewallUndo = "security.firewall.undo"
)

// firewallService is the firewall manager's HTTP-facing subset. The concrete
// *firewall.Manager satisfies it; tests inject a fake instead of driving ufw.
type firewallService interface {
	Inspect(context.Context) (protocol.FirewallResult, error)
	Plan(context.Context, protocol.FirewallRequest) (protocol.FirewallResult, error)
	Schedule(context.Context, protocol.FirewallRequest) (protocol.FirewallResult, error)
	Get(context.Context, string) (protocol.FirewallResult, error)
	Undo(context.Context, string) (protocol.FirewallResult, error)
}

// sshService is the SSH hardening manager's HTTP-facing subset. There is only
// one operation: dry-run and apply differ by the request's DryRun flag.
type sshService interface {
	Harden(context.Context, protocol.SSHHardenRequest) (protocol.SSHHardenResult, error)
}

// securityServices is the injected pair this surface needs; a nil member answers
// 503 security_unavailable instead of pretending the host has no firewall.
type securityServices struct {
	firewall firewallService
	ssh      sshService
}

// newSecurityServices wires the agent's managers into the HTTP layer. The nil
// checks matter: assigning a typed nil pointer to an interface would produce a
// non-nil interface, and the 503 gate would then dereference a nil manager.
func newSecurityServices(a *Agent) securityServices {
	var out securityServices
	if a == nil {
		return out
	}
	if a.firewall != nil {
		out.firewall = a.firewall
	}
	if a.ssh != nil {
		out.ssh = a.ssh
	}
	return out
}

// init registers the two writes with runWrite's method table.
func init() {
	writeToolMethod[apiToolSecurityFirewallApply] = http.MethodPost
	writeToolMethod[apiToolSecuritySSHHarden] = http.MethodPost
}

// routeSecurity dispatches /v1/security. Every path under it is claimed, so a
// deeper or malformed one cannot fall through to another surface's 404.
func (s *APIServer) routeSecurity(w http.ResponseWriter, r *http.Request, rid string) bool {
	p := r.URL.Path
	switch {
	case p == apiPathSecurityFirewall:
		if requireGET(w, r, rid) {
			s.handleSecurityFirewallInspect(w, r, rid)
		}
	case p == apiPathSecurityFirewallPlan:
		s.routeSecurityFirewallPlan(w, r, rid)
	case p == apiPathSecurityFirewallChanges:
		s.routeSecurityFirewallSchedule(w, r, rid)
	case strings.HasPrefix(p, apiPathSecurityFirewallChanges+"/"):
		s.routeSecurityFirewallChange(w, r, rid)
	case p == apiPathSecuritySSH:
		s.routeSecuritySSH(w, r, rid)
	case p == "/v1/security" || strings.HasPrefix(p, "/v1/security/"):
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	default:
		return false
	}
	return true
}

// routeSecurityFirewallChange splits /changes/{id} from /changes/{id}/undo. A
// trailing slash, an empty segment or a deeper path is claimed and answered 404.
func (s *APIServer) routeSecurityFirewallChange(w http.ResponseWriter, r *http.Request, rid string) {
	segs := strings.Split(strings.TrimPrefix(r.URL.Path, apiPathSecurityFirewallChanges+"/"), "/")
	switch {
	case len(segs) == 1 && segs[0] != "":
		if requireGET(w, r, rid) {
			s.handleSecurityFirewallGet(w, r, rid, segs[0])
		}
	case len(segs) == 2 && segs[0] != "" && segs[1] == "undo":
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, rid, http.MethodPost)
			return
		}
		s.handleSecurityFirewallUndo(w, r, rid, segs[0])
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	}
}

// handleSecurityFirewallInspect answers GET /v1/security/firewall. The manager
// reports an unusable host as data (available=false plus a reason code), so a
// missing ufw is a 200, not a 503.
func (s *APIServer) handleSecurityFirewallInspect(w http.ResponseWriter, r *http.Request, rid string) {
	fw, ok := s.securityFirewall(w, rid)
	if !ok {
		return
	}
	res, err := fw.Inspect(r.Context())
	if err != nil {
		writeSecurityError(w, rid, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

// routeSecurityFirewallPlan owns POST /v1/security/firewall/plan. The plan is a
// dry-run that writes nothing, so it needs no approval token.
func (s *APIServer) routeSecurityFirewallPlan(w http.ResponseWriter, r *http.Request, rid string) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, rid, http.MethodPost)
		return
	}
	fw, ok := s.securityFirewall(w, rid)
	if !ok {
		return
	}
	var req protocol.FirewallRequest
	if !decodeSecurityJSON(w, r, rid, &req) {
		return
	}
	req.Op = protocol.FirewallOpPlan
	res, err := fw.Plan(r.Context(), req)
	if err != nil {
		writeSecurityError(w, rid, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

// routeSecurityFirewallSchedule owns POST /v1/security/firewall/changes. The
// backend gate runs before runWrite, so a node without a manager answers 503
// instead of an approval failure.
func (s *APIServer) routeSecurityFirewallSchedule(w http.ResponseWriter, r *http.Request, rid string) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, rid, http.MethodPost)
		return
	}
	if _, ok := s.securityFirewall(w, rid); !ok {
		return
	}
	s.runWrite(w, r, apiToolSecurityFirewallApply, rid, s.handleSecurityFirewallSchedule)
}

// handleSecurityFirewallSchedule decodes the scheduled change and calls the
// manager. The manager validates the rule, the guard ports and the ufw backend.
func (s *APIServer) handleSecurityFirewallSchedule(w http.ResponseWriter, r *http.Request, rid string) {
	fw, ok := s.securityFirewall(w, rid)
	if !ok {
		return
	}
	var req protocol.FirewallRequest
	if !decodeSecurityJSON(w, r, rid, &req) {
		return
	}
	req.Op = protocol.FirewallOpSchedule
	res, err := fw.Schedule(r.Context(), req)
	if err != nil {
		writeSecurityError(w, rid, err)
		return
	}
	target := ""
	if res.Change != nil {
		target = res.Change.ID
	} else if req.Rule != nil {
		target = req.Rule.ID
	}
	s.emitActionAudit(r, "security.firewall.schedule", apiToolSecurityFirewallApply,
		target, nil)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

// handleSecurityFirewallGet answers GET /v1/security/firewall/changes/{id}.
func (s *APIServer) handleSecurityFirewallGet(w http.ResponseWriter, r *http.Request, rid, id string) {
	fw, ok := s.securityFirewall(w, rid)
	if !ok {
		return
	}
	res, err := fw.Get(r.Context(), id)
	if err != nil {
		writeSecurityError(w, rid, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

// handleSecurityFirewallUndo answers POST /v1/security/firewall/changes/{id}/undo.
// Undo is §4.7's stop-loss exception: it runs without an approval token but the
// API still authenticates and the manager still checks the change's state.
func (s *APIServer) handleSecurityFirewallUndo(w http.ResponseWriter, r *http.Request, rid, id string) {
	fw, ok := s.securityFirewall(w, rid)
	if !ok {
		return
	}
	res, err := fw.Undo(r.Context(), id)
	if err != nil {
		writeSecurityError(w, rid, err)
		return
	}
	s.emitActionAudit(r, apiToolSecurityFirewallUndo, apiToolSecurityFirewallUndo, id, nil)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

// routeSecuritySSH owns POST /v1/security/ssh. A dry-run is a read and answers
// without approval; an apply goes through runWrite with security.ssh.harden.
// The body is decoded once to learn dry_run and restored, because approval
// hashes the raw bytes the handler acted on.
func (s *APIServer) routeSecuritySSH(w http.ResponseWriter, r *http.Request, rid string) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, rid, http.MethodPost)
		return
	}
	if _, ok := s.securitySSH(w, rid); !ok {
		return
	}
	var req protocol.SSHHardenRequest
	if !decodeSecurityJSON(w, r, rid, &req) {
		return
	}
	if req.DryRun {
		s.writeSecuritySSH(w, r, rid, req)
		return
	}
	s.runWrite(w, r, apiToolSecuritySSHHarden, rid,
		func(w http.ResponseWriter, r *http.Request, rid string) {
			s.writeSecuritySSH(w, r, rid, req)
		})
}

// writeSecuritySSH calls the fixed SSH hardening backend and answers one result.
func (s *APIServer) writeSecuritySSH(w http.ResponseWriter, r *http.Request, rid string,
	req protocol.SSHHardenRequest) {
	ssh, ok := s.securitySSH(w, rid)
	if !ok {
		return
	}
	res, err := ssh.Harden(r.Context(), req)
	if err != nil {
		writeSecurityError(w, rid, err)
		return
	}
	if !req.DryRun {
		s.emitActionAudit(r, apiToolSecuritySSHHarden, apiToolSecuritySSHHarden,
			res.ConfigPath, nil)
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

// securityFirewall is the fail-closed gate for a missing firewall manager.
func (s *APIServer) securityFirewall(w http.ResponseWriter, rid string) (firewallService, bool) {
	if s.security.firewall == nil {
		writeAPIError(w, http.StatusServiceUnavailable, codeSecurityUnavailable,
			"防火墙管理器未初始化", rid)
		return nil, false
	}
	return s.security.firewall, true
}

// securitySSH is the fail-closed gate for a missing SSH manager.
func (s *APIServer) securitySSH(w http.ResponseWriter, rid string) (sshService, bool) {
	if s.security.ssh == nil {
		writeAPIError(w, http.StatusServiceUnavailable, codeSecurityUnavailable,
			"SSH 加固执行器未初始化", rid)
		return nil, false
	}
	return s.security.ssh, true
}

// decodeSecurityJSON reads a required-or-optional JSON body and puts it back so
// the approval gate hashes the same bytes. An absent or blank body is valid;
// unknown fields and trailing values are rejected.
func decodeSecurityJSON(w http.ResponseWriter, r *http.Request, rid string, v any) bool {
	if r.Body == nil {
		return true
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, securityJSONBodyMaxBytes+1))
	if err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid,
			"cannot read request body", rid)
		return false
	}
	if len(raw) > securityJSONBodyMaxBytes {
		writePayloadTooLarge(w, rid, "request body exceeds the JSON endpoint limit")
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	if len(bytes.TrimSpace(raw)) == 0 {
		return true
	}
	if err := decodeStrict(raw, v); err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid,
			"request body is not valid JSON", rid)
		return false
	}
	return true
}

// writeSecurityError maps a firewall or SSH backend failure onto the §5.4
// envelope. The code is the one the backend assigned; an uncoded deadline is the
// generic timeout and anything else is security_error, so a client always sees a
// stable code.
func writeSecurityError(w http.ResponseWriter, rid string, err error) {
	code := ""
	var coded interface{ Code() string }
	if errors.As(err, &coded) {
		code = coded.Code()
	}
	if code == "" {
		if errors.Is(err, context.DeadlineExceeded) {
			code = codeSecurityTimeout
		} else {
			code = codeSecurityError
		}
	}
	writeAPIError(w, securityHTTPStatus(code), code, err.Error(), rid)
}

// securityHTTPStatus is this surface's stable code -> HTTP map: malformed input
// is 422, a busy or terminal change is 409, a missing change is 404, an
// unavailable host capability is 503, a timeout is 504 and a write/verify
// failure is 502.
func securityHTTPStatus(code string) int {
	switch code {
	case protocol.CodeFirewallRuleInvalid, protocol.CodeFirewallConfirmInvalid,
		protocol.CodeFirewallPlanExpired,
		protocol.CodeSSHConfigInvalid, protocol.CodeSSHUserInvalid,
		protocol.CodeSSHPortInvalid, protocol.CodeSSHIncludePortUnsupported,
		protocol.CodeSSHPublicKeyInvalid:
		return http.StatusUnprocessableEntity
	case protocol.CodeFirewallRuleExists, protocol.CodeFirewallBusy,
		protocol.CodeFirewallCancelClosed, protocol.CodeFirewallNotUndoable,
		protocol.CodeSSHNoChanges, protocol.CodeSSHPublicKeyMissing,
		protocol.CodeSSHBusy:
		return http.StatusConflict
	case protocol.CodeFirewallChangeNotFound:
		return http.StatusNotFound
	case protocol.CodeFirewallUnavailable, protocol.CodeFirewallUFWMissing,
		protocol.CodeFirewallInactive, protocol.CodeFirewallBackendUnsupported,
		protocol.CodeSSHUnavailable, protocol.CodeSSHConfigMissing,
		protocol.CodeSSHSshdMissing, protocol.CodeSSHSystemdMissing,
		protocol.CodeSSHUnitMissing, codeSecurityUnavailable:
		return http.StatusServiceUnavailable
	case codeSecurityTimeout:
		return http.StatusGatewayTimeout
	default:
		return http.StatusBadGateway
	}
}
