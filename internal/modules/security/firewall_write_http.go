package security

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"saopanel/internal/core/approval"
	"saopanel/pkg/protocol"
)

func (m *Module) handleFirewallRules(w http.ResponseWriter, r *http.Request) {
	if !securityAdmin(w, r) {
		return
	}
	dryRun, err := parseDryRun(r)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, CodeRequestInvalid, err.Error())
		return
	}
	if r.Method == http.MethodGet && !dryRun {
		res, err := m.FirewallRules(r.Context())
		writeFirewallResult(w, res, err)
		return
	}
	var in FirewallRuleInput
	if err := decodeFirewallBody(w, r, &in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, CodeRequestInvalid, err.Error())
		return
	}
	actor := approval.ActorFrom(r.Context())
	if dryRun {
		res, err := m.FirewallPlan(r.Context(), in, actor)
		writeFirewallResult(w, res, err)
		return
	}
	res, err := m.ScheduleFirewall(r.Context(), in, actor)
	writeFirewallResult(w, res, err)
}

func (m *Module) handleFirewallChange(w http.ResponseWriter, r *http.Request) {
	if !securityAdmin(w, r) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	res, err := m.FirewallChange(r.Context(), id, approval.ActorFrom(r.Context()))
	writeFirewallResult(w, res, err)
}

func (m *Module) handleFirewallUndo(w http.ResponseWriter, r *http.Request) {
	if !securityAdmin(w, r) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	res, err := m.UndoFirewall(r.Context(), id, approval.ActorFrom(r.Context()))
	writeFirewallResult(w, res, err)
}

func decodeFirewallBody(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return coded(CodeRequestInvalid, "防火墙请求无效："+err.Error())
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return coded(CodeRequestInvalid, "防火墙请求包含多余 JSON 值")
	}
	return nil
}

func writeFirewallResult(w http.ResponseWriter, res protocol.FirewallResult, err error) {
	if err != nil {
		writeFirewallError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func writeFirewallError(w http.ResponseWriter, err error) {
	code := errorCode(err)
	if code == "" {
		code = protocol.CodeFirewallUnavailable
	}
	writeError(w, firewallHTTPStatus(code), code, err.Error())
}

func firewallHTTPStatus(code string) int {
	switch code {
	case CodeAgentUnavailable, protocol.CodeNodeOffline,
		protocol.CodeFirewallUnavailable, protocol.CodeFirewallUFWMissing,
		protocol.CodeFirewallInactive, protocol.CodeFirewallBackendUnsupported:
		return http.StatusServiceUnavailable
	case protocol.CodeFirewallBusy, protocol.CodeFirewallCancelClosed,
		protocol.CodeFirewallPlanExpired:
		return http.StatusConflict
	case protocol.CodeFirewallChangeNotFound:
		return http.StatusNotFound
	case CodeRequestInvalid, CodeConfirmInvalid, "args_invalid",
		protocol.CodeFirewallRuleInvalid, protocol.CodeFirewallConfirmInvalid,
		protocol.CodeFirewallRuleExists, protocol.CodeFirewallNotUndoable:
		return http.StatusUnprocessableEntity
	case protocol.CodeFirewallApplyFailed, protocol.CodeFirewallGuardFailed,
		protocol.CodeFirewallRollbackFailed, protocol.CodeFirewallInspectFailed:
		return http.StatusBadGateway
	default:
		return http.StatusInternalServerError
	}
}
