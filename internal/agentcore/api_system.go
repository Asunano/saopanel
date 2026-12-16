package agentcore

// P4a-5: the HTTP surface of host services and processes (agent-api §9.8).
//
// Served here: GET /v1/services, /v1/services/{unit}, POST .../{action},
// GET /v1/processes and DELETE /v1/processes/{pid}. Execution stays in the
// fixed system.* backend (service_tool.go); this file validates, routes
// through runWrite and maps codes. A kill is destructive: ?confirm= repeats the PID.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"

	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

const (
	apiPathServices  = "/v1/services"
	apiPathProcesses = "/v1/processes"

	// systemJSONBodyMaxBytes bounds the optional confirm body; it is far below
	// the 1 MiB request bound, so an oversized body fails here, not in a backend.
	systemJSONBodyMaxBytes = 64 << 10

	// serviceNotFoundCode is the 404 of GET /v1/services/{unit}.
	serviceNotFoundCode = "service_not_found"

	// systemServiceDetailLimit is the protocol maximum for the backing query:
	// the detail read then requires an exact name match in that window.
	systemServiceDetailLimit = 500
)

// init registers the two write methods with runWrite's table, as sites does.
func init() {
	writeToolMethod[protocol.SystemServiceTool] = http.MethodPost
	writeToolMethod[apiToolSystemProcessKill] = http.MethodDelete
}

// routeSystem dispatches /v1/services and /v1/processes, claiming every path
// under either prefix so a malformed one is this surface's 404.
func (s *APIServer) routeSystem(w http.ResponseWriter, r *http.Request, rid string) bool {
	switch {
	case r.URL.Path == apiPathServices:
		if requireGET(w, r, rid) {
			s.handleSystemServices(w, r, rid)
		}
		return true
	case strings.HasPrefix(r.URL.Path, apiPathServices+"/"):
		s.routeSystemServicePath(w, r, rid)
		return true
	case r.URL.Path == apiPathProcesses:
		if requireGET(w, r, rid) {
			s.handleSystemProcesses(w, r, rid)
		}
		return true
	case strings.HasPrefix(r.URL.Path, apiPathProcesses+"/"):
		s.routeSystemProcessPath(w, r, rid)
		return true
	default:
		return false
	}
}

// routeSystemServicePath splits /v1/services/{unit} (read) from
// /v1/services/{unit}/{action} (write). A trailing slash, an empty segment or a
// deeper path is still claimed and answered 404.
func (s *APIServer) routeSystemServicePath(w http.ResponseWriter, r *http.Request, rid string) {
	segs := strings.Split(strings.TrimPrefix(r.URL.Path, apiPathServices+"/"), "/")
	switch {
	case len(segs) == 1 && segs[0] != "":
		if requireGET(w, r, rid) {
			s.handleSystemService(w, r, rid, segs[0])
		}
	case len(segs) == 2 && segs[0] != "" && segs[1] != "":
		s.routeSystemServiceAction(w, r, rid, segs[0], segs[1])
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	}
}

// routeSystemServiceAction is POST /v1/services/{unit}/{action}. Every action
// is the one system.service tool; the action word is validated by
// protocol.NormalizeServiceRequest inside the handler, which is also where the
// protected-unit and panel-confirm rules live.
func (s *APIServer) routeSystemServiceAction(w http.ResponseWriter, r *http.Request, rid, unit, action string) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, rid, http.MethodPost)
		return
	}
	if _, ok := s.systemBackend(w, rid); !ok {
		return
	}
	s.runWrite(w, r, protocol.SystemServiceTool, rid,
		func(w http.ResponseWriter, r *http.Request, rid string) {
			s.handleSystemServiceAction(w, r, rid, unit, action)
		})
}

// routeSystemProcessPath claims /v1/processes/{pid}: DELETE kills, GET does
// not exist. A deeper path is a 404 of this surface.
func (s *APIServer) routeSystemProcessPath(w http.ResponseWriter, r *http.Request, rid string) {
	segs := strings.Split(strings.TrimPrefix(r.URL.Path, apiPathProcesses+"/"), "/")
	if len(segs) != 1 || segs[0] == "" {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
		return
	}
	if r.Method != http.MethodDelete {
		writeMethodNotAllowed(w, rid, http.MethodDelete)
		return
	}
	if _, ok := s.systemBackend(w, rid); !ok {
		return
	}
	s.runWrite(w, r, apiToolSystemProcessKill, rid,
		func(w http.ResponseWriter, r *http.Request, rid string) {
			s.handleSystemProcessKill(w, r, rid, segs[0])
		})
}

// handleSystemServices answers GET /v1/services?query=&state=&limit=. The
// backend filters, bounds and sets truncated; the handler only normalises the
// request so an invalid state/limit is 422 before any systemd call.
func (s *APIServer) handleSystemServices(w http.ResponseWriter, r *http.Request, rid string) {
	backend, ok := s.systemBackend(w, rid)
	if !ok {
		return
	}
	q := r.URL.Query()
	req := protocol.SystemServicesRequest{Query: q.Get("query"), State: q.Get("state")}
	limit, ok := systemLimitArg(w, rid, q.Get("limit"))
	if !ok {
		return
	}
	req.Limit = limit
	if err := protocol.NormalizeServicesRequest(&req); err != nil {
		writeSystemError(w, rid, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(),
		protocol.SystemTimeout(protocol.SystemServicesTool))
	defer cancel()
	out, err := backend.Services(ctx, req)
	if err != nil {
		writeSystemError(w, rid, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: out, RequestID: rid})
}

// handleSystemService answers GET /v1/services/{unit}. It asks the backend for
// query=unit and accepts only an exact name match: a substring hit is another
// unit, not this one, and answers 404 service_not_found.
func (s *APIServer) handleSystemService(w http.ResponseWriter, r *http.Request, rid, unit string) {
	backend, ok := s.systemBackend(w, rid)
	if !ok {
		return
	}
	req := protocol.SystemServicesRequest{
		Query: unit, State: "all", Limit: systemServiceDetailLimit,
	}
	if err := protocol.NormalizeServicesRequest(&req); err != nil {
		writeSystemError(w, rid, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(),
		protocol.SystemTimeout(protocol.SystemServicesTool))
	defer cancel()
	out, err := backend.Services(ctx, req)
	if err != nil {
		writeSystemError(w, rid, err)
		return
	}
	for _, row := range out.Services {
		if row.Name == unit {
			writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: row, RequestID: rid})
			return
		}
	}
	writeAPIError(w, http.StatusNotFound, serviceNotFoundCode,
		"service "+unit+" is not present on this node", rid)
}

// handleSystemServiceAction runs one lifecycle action. confirm is optional for
// ordinary units and must equal the unit for the panel's own service
// (protocol.NormalizeServiceRequest enforces that); the backend executes it.
func (s *APIServer) handleSystemServiceAction(w http.ResponseWriter, r *http.Request, rid, unit, action string) {
	var body struct {
		Confirm string `json:"confirm,omitempty"`
	}
	if !decodeSystemJSON(w, r, rid, &body) {
		return
	}
	backend, ok := s.systemBackend(w, rid)
	if !ok {
		return
	}
	req := protocol.SystemServiceRequest{Unit: unit, Action: action, Confirm: body.Confirm}
	if err := protocol.NormalizeServiceRequest(&req); err != nil {
		writeSystemError(w, rid, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(),
		protocol.SystemTimeout(protocol.SystemServiceTool))
	defer cancel()
	out, err := backend.Service(ctx, req)
	if err != nil {
		writeSystemError(w, rid, err)
		return
	}
	s.emitActionAudit(r, "system.service."+action, protocol.SystemServiceTool, unit, nil)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: out, RequestID: rid})
}

// handleSystemProcesses answers GET /v1/processes?query=&sort=&limit=.
func (s *APIServer) handleSystemProcesses(w http.ResponseWriter, r *http.Request, rid string) {
	backend, ok := s.systemBackend(w, rid)
	if !ok {
		return
	}
	q := r.URL.Query()
	req := protocol.SystemProcessesRequest{Query: q.Get("query"), Sort: q.Get("sort")}
	limit, ok := systemLimitArg(w, rid, q.Get("limit"))
	if !ok {
		return
	}
	req.Limit = limit
	if err := protocol.NormalizeProcessesRequest(&req); err != nil {
		writeSystemError(w, rid, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(),
		protocol.SystemTimeout(protocol.SystemProcessesTool))
	defer cancel()
	out, err := backend.Processes(ctx, req)
	if err != nil {
		writeSystemError(w, rid, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: out, RequestID: rid})
}

// handleSystemProcessKill answers DELETE /v1/processes/{pid}?confirm=. The PID
// is both the target and the typed confirmation: NormalizeKillRequest rejects
// PID 1, an invalid PID and a confirm that names another process before the
// backend is called.
func (s *APIServer) handleSystemProcessKill(w http.ResponseWriter, r *http.Request, rid, pidRaw string) {
	pid, err := strconv.Atoi(pidRaw)
	if err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, protocol.CodeProcessInvalid,
			"PID 必须是整数", rid)
		return
	}
	backend, ok := s.systemBackend(w, rid)
	if !ok {
		return
	}
	req := protocol.SystemProcessKillRequest{PID: pid, Confirm: r.URL.Query().Get("confirm")}
	if err := protocol.NormalizeKillRequest(&req); err != nil {
		writeSystemError(w, rid, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(),
		protocol.SystemTimeout(protocol.SystemProcessKillTool))
	defer cancel()
	out, err := backend.Kill(ctx, req)
	if err != nil {
		writeSystemError(w, rid, err)
		return
	}
	s.emitActionAudit(r, apiToolSystemProcessKill, apiToolSystemProcessKill,
		strconv.Itoa(pid), nil)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: out, RequestID: rid})
}

// systemBackend is the fail-closed gate: a server with no agentService or no
// backend answers 503 system_unavailable instead of guessing at /proc.
func (s *APIServer) systemBackend(w http.ResponseWriter, rid string) (serviceBackend, bool) {
	if s.system != nil && s.system.backend != nil {
		return s.system.backend, true
	}
	writeAPIError(w, http.StatusServiceUnavailable, protocol.CodeSystemUnavailable,
		"系统管理器未初始化", rid)
	return nil, false
}

// systemLimitArg parses the optional limit query. An empty value means "let the
// protocol apply its default"; a non-number is a 422, not a silent default.
func systemLimitArg(w http.ResponseWriter, rid, raw string) (int, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, protocol.CodeSystemRequest,
			"limit 必须是整数", rid)
		return 0, false
	}
	return n, true
}

// decodeSystemJSON reads the optional confirm body. An absent or blank body is
// valid; unknown fields are rejected so a typo cannot look like a valid
// confirmation.
func decodeSystemJSON(w http.ResponseWriter, r *http.Request, rid string, v any) bool {
	if r.Body == nil {
		return true
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, systemJSONBodyMaxBytes+1))
	if err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, protocol.CodeSystemRequest,
			"cannot read request body", rid)
		return false
	}
	if len(raw) > systemJSONBodyMaxBytes {
		writePayloadTooLarge(w, rid, "request body exceeds the JSON endpoint limit")
		return false
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return true
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, protocol.CodeSystemRequest,
			"request body is not valid JSON", rid)
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeAPIError(w, http.StatusUnprocessableEntity, protocol.CodeSystemRequest,
			"request body has trailing data", rid)
		return false
	}
	return true
}

// writeSystemError maps a backend failure onto the §5.4 envelope. Invalid
// request fields are 422, protected units/processes 403, a failed action 409,
// and an unavailable systemd/backend or timeout 503.
func writeSystemError(w http.ResponseWriter, rid string, err error) {
	code := protocol.SystemCodeOf(err)
	if code == "" {
		if errors.Is(err, context.DeadlineExceeded) {
			code = protocol.CodeSystemTimeout
		} else {
			code = protocol.CodeSystemError
		}
	}
	writeAPIError(w, systemHTTPStatus(code), code, err.Error(), rid)
}

// requireRouteConfirm is the §4.7 confirm check for this surface. The system
// kill repeats the PID in ?confirm= (already part of args_hash); every other
// destructive tool falls through to the body-based site rule unchanged.
func requireRouteConfirm(w http.ResponseWriter, r *http.Request, tool string, body []byte, rid string) bool {
	if tool != apiToolSystemProcessKill {
		return requireConfirm(w, r, tool, body, rid)
	}
	target := path.Base(r.URL.Path)
	confirm := strings.TrimSpace(r.URL.Query().Get("confirm"))
	switch {
	case confirm == "":
		return writeConfirmError(w, rid, "confirm_required",
			"killing a process must repeat its PID in the query's confirm")
	case confirm != target:
		return writeConfirmError(w, rid, "confirm_mismatch",
			"confirm does not name the target of this call")
	default:
		return true
	}
}

// systemHTTPStatus is the protocol-code to HTTP mapping of this surface.
func systemHTTPStatus(code string) int {
	switch code {
	case protocol.CodeUnitProtected, protocol.CodeProcessProtected:
		return http.StatusForbidden
	case protocol.CodeUnitInvalid, protocol.CodeUnitConfirm, protocol.CodeServiceAction,
		protocol.CodeProcessInvalid, protocol.CodeProcessConfirm, protocol.CodeSystemRequest:
		return http.StatusUnprocessableEntity
	case protocol.CodeProcessNotFound:
		return http.StatusNotFound
	case protocol.CodeServiceFailed:
		return http.StatusConflict
	case protocol.CodeSystemUnavailable, protocol.CodeSystemdUnavailable,
		protocol.CodeSystemTimeout, protocol.CodeSystemError:
		return http.StatusServiceUnavailable
	default:
		return http.StatusServiceUnavailable
	}
}
