package system

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/pkg/protocol"
)

const codeAdminRequired = "system_admin_required"

func (m *Module) handleServices(w http.ResponseWriter, r *http.Request) {
	if !systemAdmin(w, r) {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	req := protocol.SystemServicesRequest{
		Query: r.URL.Query().Get("query"),
		State: r.URL.Query().Get("state"),
		Limit: limit,
	}
	if err := protocol.NormalizeServicesRequest(&req); err != nil {
		writeSystemError(w, err)
		return
	}
	raw, err := m.callTool(r.Context(), protocol.SystemServicesTool, req)
	if err != nil {
		writeSystemError(w, err)
		return
	}
	out, err := decodeResult[protocol.SystemServicesResult](raw, "服务列表")
	if err != nil {
		writeSystemError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type serviceActionBody struct {
	Confirm string `json:"confirm,omitempty"`
}

func (m *Module) handleServiceAction(w http.ResponseWriter, r *http.Request) {
	if !systemAdmin(w, r) {
		return
	}
	var body serviceActionBody
	if err := decodeOptional(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, protocol.CodeSystemRequest, err.Error())
		return
	}
	req := protocol.SystemServiceRequest{
		Unit: r.PathValue("unit"), Action: r.PathValue("action"), Confirm: body.Confirm,
	}
	if err := protocol.NormalizeServiceRequest(&req); err != nil {
		writeSystemError(w, err)
		return
	}
	raw, err := m.callTool(r.Context(), protocol.SystemServiceTool, req)
	if err != nil {
		audit.Emit(r.Context(), audit.Event{
			Event: "system.service.failed", Module: Name, Tool: "system.service",
			Actor: approval.ActorFrom(r.Context()),
			Extra: map[string]any{"unit": req.Unit, "action": req.Action, "error": err.Error()},
		})
		writeSystemError(w, err)
		return
	}
	out, err := decodeResult[protocol.SystemServiceResult](raw, "服务操作结果")
	if err != nil {
		writeSystemError(w, err)
		return
	}
	audit.Emit(r.Context(), audit.Event{
		Event: "system.service." + req.Action, Module: Name, Tool: "system.service",
		Actor: approval.ActorFrom(r.Context()),
		Extra: map[string]any{"unit": req.Unit, "ok": out.OK},
	})
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleProcesses(w http.ResponseWriter, r *http.Request) {
	if !systemAdmin(w, r) {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	req := protocol.SystemProcessesRequest{
		Query: r.URL.Query().Get("query"),
		Sort:  r.URL.Query().Get("sort"),
		Limit: limit,
	}
	if err := protocol.NormalizeProcessesRequest(&req); err != nil {
		writeSystemError(w, err)
		return
	}
	raw, err := m.callTool(r.Context(), protocol.SystemProcessesTool, req)
	if err != nil {
		writeSystemError(w, err)
		return
	}
	out, err := decodeResult[protocol.SystemProcessesResult](raw, "进程列表")
	if err != nil {
		writeSystemError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleProcessKill(w http.ResponseWriter, r *http.Request) {
	if !systemAdmin(w, r) {
		return
	}
	pid, err := strconv.Atoi(r.PathValue("pid"))
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, protocol.CodeProcessInvalid, "PID 必须是整数")
		return
	}
	req := protocol.SystemProcessKillRequest{PID: pid, Confirm: r.URL.Query().Get("confirm")}
	if err := protocol.NormalizeKillRequest(&req); err != nil {
		writeSystemError(w, err)
		return
	}
	raw, err := m.callTool(r.Context(), protocol.SystemProcessKillTool, req)
	if err != nil {
		writeSystemError(w, err)
		return
	}
	out, err := decodeResult[protocol.SystemProcessKillResult](raw, "进程操作结果")
	if err != nil {
		writeSystemError(w, err)
		return
	}
	audit.Emit(r.Context(), audit.Event{
		Event: "system.process.kill", Module: Name, Tool: "system.process_kill",
		Actor: approval.ActorFrom(r.Context()),
		Extra: map[string]any{"pid": pid, "terminated": out.Terminated},
	})
	writeJSON(w, http.StatusOK, out)
}

func systemAdmin(w http.ResponseWriter, r *http.Request) bool {
	if approval.RoleFrom(r.Context()) == "admin" {
		return true
	}
	writeError(w, http.StatusForbidden, codeAdminRequired, "administrator role required")
	return false
}

func decodeOptional(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		if err == nil {
			return errors.New("请求包含多余 JSON 值")
		}
		return err
	}
	return nil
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

func writeSystemError(w http.ResponseWriter, err error) {
	code := errorCode(err)
	if code == "" {
		code = protocol.CodeSystemError
	}
	writeError(w, systemHTTPStatus(code), code, err.Error())
}

func errorCode(err error) string {
	if code := protocol.SystemCodeOf(err); code != "" {
		return code
	}
	if coded, ok := err.(interface{ Code() string }); ok {
		return coded.Code()
	}
	return ""
}

func systemHTTPStatus(code string) int {
	switch code {
	case codeAdminRequired, protocol.CodeUnitProtected, protocol.CodeProcessProtected:
		return http.StatusForbidden
	case protocol.CodeUnitInvalid, protocol.CodeUnitConfirm, protocol.CodeServiceAction,
		protocol.CodeProcessInvalid, protocol.CodeProcessConfirm, protocol.CodeSystemRequest:
		return http.StatusUnprocessableEntity
	case protocol.CodeProcessNotFound:
		return http.StatusNotFound
	case protocol.CodeSystemdUnavailable, protocol.CodeSystemUnavailable, "node_offline":
		return http.StatusServiceUnavailable
	case protocol.CodeSystemTimeout:
		return http.StatusGatewayTimeout
	case protocol.CodeSystemError, protocol.CodeServiceFailed:
		return http.StatusBadGateway
	default:
		return http.StatusInternalServerError
	}
}
