package security

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"saopanel/internal/core/approval"
	"saopanel/pkg/protocol"
)

func (m *Module) handleSSHHarden(w http.ResponseWriter, r *http.Request) {
	if !securityAdmin(w, r) {
		return
	}
	dryRun, err := parseDryRun(r)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, CodeRequestInvalid, err.Error())
		return
	}
	var in SSHHardenInput
	if err := decodeJSONBody(w, r, &in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, CodeRequestInvalid, err.Error())
		return
	}
	if !dryRun && strings.TrimSpace(in.Confirm) == "" {
		writeError(w, http.StatusUnprocessableEntity, CodeConfirmInvalid, "应用 SSH 加固需要输入主机名确认")
		return
	}
	res, err := m.HardenSSH(r.Context(), in, dryRun, approval.ActorFrom(r.Context()))
	if err != nil {
		writeSSHHardenError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func parseDryRun(r *http.Request) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("dry_run"))) {
	case "", "0", "false", "no":
		return false, nil
	case "1", "true", "yes":
		return true, nil
	default:
		return false, coded(CodeRequestInvalid, "dry_run 只接受 1/0/true/false")
	}
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return coded(CodeRequestInvalid, "SSH 加固请求无效："+err.Error())
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return coded(CodeRequestInvalid, "SSH 加固请求包含多余 JSON 值")
	}
	return nil
}

func writeSSHHardenError(w http.ResponseWriter, err error) {
	code := errorCode(err)
	if code == "" {
		code = protocol.CodeSSHUnavailable
	}
	status := sshHardenStatus(code)
	writeError(w, status, code, err.Error())
}

func sshHardenStatus(code string) int {
	switch code {
	case CodeAgentUnavailable, protocol.CodeNodeOffline,
		protocol.CodeSSHUnavailable, protocol.CodeSSHConfigMissing,
		protocol.CodeSSHSshdMissing, protocol.CodeSSHSystemdMissing,
		protocol.CodeSSHUnitMissing:
		return http.StatusServiceUnavailable
	case protocol.CodeSSHBusy:
		return http.StatusConflict
	case CodeRequestInvalid, CodeConfirmInvalid, "args_invalid",
		protocol.CodeSSHConfigInvalid, protocol.CodeSSHUserInvalid,
		protocol.CodeSSHPortInvalid, protocol.CodeSSHNoChanges,
		protocol.CodeSSHIncludePortUnsupported, protocol.CodeSSHPublicKeyMissing,
		protocol.CodeSSHPublicKeyInvalid, protocol.CodeSSHValidateFailed:
		return http.StatusUnprocessableEntity
	case protocol.CodeSSHReloadFailed:
		return http.StatusBadGateway
	default:
		return http.StatusInternalServerError
	}
}
