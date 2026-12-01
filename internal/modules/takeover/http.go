package takeover

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"saopanel/internal/core/approval"
	"saopanel/pkg/protocol"
)

func (m *Module) handleRuntimes(w http.ResponseWriter, r *http.Request) {
	if !takeoverAdmin(w, r) {
		return
	}
	raw, err := m.callAgent(r.Context(), protocol.RuntimeDetectTool, struct{}{})
	if err != nil {
		writeTakeoverError(w, err)
		return
	}
	var out protocol.RuntimeDetectResult
	if err := json.Unmarshal(raw, &out); err != nil {
		writeTakeoverError(w, coded(protocol.CodeRuntimeDetectFailed,
			"agent 返回了无法解析的运行时探测结果"))
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleNginxStatus(w http.ResponseWriter, r *http.Request) {
	if !takeoverAdmin(w, r) {
		return
	}
	raw, err := m.callAgent(r.Context(), protocol.NginxAdoptTool,
		protocol.NginxAdoptRequest{DryRun: true})
	if err != nil {
		writeTakeoverError(w, err)
		return
	}
	m.writeNginxResult(w, raw)
}

func (m *Module) handleNginxAdopt(w http.ResponseWriter, r *http.Request) {
	if !takeoverAdmin(w, r) {
		return
	}
	dryRun, err := parseDryRun(r)
	if err != nil {
		writeTakeoverError(w, err)
		return
	}
	req := protocol.NginxAdoptRequest{DryRun: dryRun}
	if dryRun {
		if err := decodeOptionalEmpty(w, r); err != nil {
			writeTakeoverError(w, coded(protocol.CodeTakeoverRequestInvalid,
				"nginx 预演请求无效："+err.Error()))
			return
		}
	} else {
		var body struct {
			PlanToken string `json:"plan_token"`
			Confirm   string `json:"confirm"`
		}
		if err := decodeStrictBody(w, r, &body); err != nil {
			writeTakeoverError(w, coded(protocol.CodeTakeoverRequestInvalid,
				"nginx 接管请求无效："+err.Error()))
			return
		}
		req.PlanToken, req.Confirm = body.PlanToken, body.Confirm
		if strings.TrimSpace(req.PlanToken) == "" || strings.TrimSpace(req.Confirm) == "" {
			writeTakeoverError(w, coded(protocol.CodeTakeoverRequestInvalid,
				"应用 nginx 接管需要 plan_token 和主机名 confirm"))
			return
		}
	}
	raw, err := m.callAgent(r.Context(), protocol.NginxAdoptTool, req)
	if err != nil {
		writeTakeoverError(w, err)
		return
	}
	m.writeNginxResult(w, raw)
}

func (m *Module) writeNginxResult(w http.ResponseWriter, raw json.RawMessage) {
	var out protocol.NginxAdoptResult
	if err := json.Unmarshal(raw, &out); err != nil {
		writeTakeoverError(w, coded(protocol.CodeTakeoverUnavailable,
			"agent 返回了无法解析的 nginx 接管结果"))
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func parseDryRun(r *http.Request) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("dry_run"))) {
	case "", "0", "false", "no":
		return false, nil
	case "1", "true", "yes":
		return true, nil
	default:
		return false, coded(protocol.CodeTakeoverRequestInvalid,
			"dry_run 只接受 1/0/true/false")
	}
}

func decodeStrictBody(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("请求包含多余 JSON 值")
		}
		return err
	}
	return nil
}

func decodeOptionalEmpty(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var body struct{}
	if err := dec.Decode(&body); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("请求包含多余 JSON 值")
		}
		return err
	}
	return nil
}

func takeoverAdmin(w http.ResponseWriter, r *http.Request) bool {
	if approval.RoleFrom(r.Context()) == "admin" {
		return true
	}
	writeError(w, http.StatusForbidden, protocol.CodeTakeoverAdminRequired,
		"administrator role required")
	return false
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"ok":    false,
		"error": map[string]string{"code": code, "message": msg},
	})
}

func writeTakeoverError(w http.ResponseWriter, err error) {
	code := codeOf(err)
	if code == "" {
		code = protocol.CodeTakeoverUnavailable
	}
	writeError(w, takeoverHTTPStatus(code), code, err.Error())
}

func takeoverHTTPStatus(code string) int {
	switch code {
	case protocol.CodeTakeoverAdminRequired:
		return http.StatusForbidden
	case protocol.CodeTakeoverRequestInvalid, protocol.CodeTakeoverConfirmInvalid,
		protocol.CodeNginxConfigInvalid:
		return http.StatusUnprocessableEntity
	case protocol.CodeTakeoverPlanInvalid, protocol.CodeNginxIncludeConflict,
		protocol.CodeNginxBusy:
		return http.StatusConflict
	case protocol.CodeTakeoverAgentUnavailable, protocol.CodeTakeoverNotRoot,
		protocol.CodeTakeoverUnsupportedOS, protocol.CodeTakeoverUnavailable,
		protocol.CodeNginxUnavailable, protocol.CodeNginxAlreadyManaged,
		protocol.CodeNginxConfUnavailable, protocol.CodeNodeOffline:
		return http.StatusServiceUnavailable
	case protocol.CodeRuntimeDetectFailed, protocol.CodeNginxTestFailed,
		protocol.CodeNginxReloadFailed, protocol.CodeNginxRollbackFailed:
		return http.StatusBadGateway
	default:
		return http.StatusInternalServerError
	}
}
