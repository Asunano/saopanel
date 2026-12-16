package api

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/go-chi/chi/v5/middleware"
	"saopanel/internal/bff"
)

const (
	agentLogsLifecyclePath    = "/v1/logs/lifecycle"
	agentLogsLifecycleRunPath = "/v1/logs/lifecycle/run"
	agentPanelBackupRunPath   = "/v1/logs/panel-backups/run"
)

// mountAgentLogsLifecycleRoutes mounts the two panel-owned log rotation writes
// before the kind catch-all. GET stays on the generic logs read proxy.
func mountAgentLogsLifecycleRoutes(r chi.Router, o Options) {
	for _, prefix := range []string{"/nodes/{id}", ""} {
		r.Put(prefix+agentLogsLifecyclePath, o.handleAgentLogsLifecycleWrite)
		r.Post(prefix+agentLogsLifecycleRunPath, o.handleAgentLogsLifecycleWrite)
		r.Post(prefix+agentPanelBackupRunPath, o.handleAgentLogsLifecycleWrite)
	}
}

func (o Options) handleAgentLogsLifecycleWrite(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	agentPath, tool, risk, ok := agentLogsLifecycleWriteRoute(r)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only the documented log lifecycle writes are proxied")
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	body, ok := readAgentWriteBody(w, r)
	if !ok {
		return
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method:    r.Method,
		NodeID:    id,
		Path:      agentPath,
		Header:    forwardAgentHeaders(r.Header, agentWriteHeaders),
		BodyBytes: body,
		Approval:  &bff.ApprovalRequest{NodeID: id, Tool: tool, Risk: risk, Actor: agentWriteActor(r)},
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

func agentLogsLifecycleWriteRoute(r *http.Request) (string, string, string, bool) {
	switch {
	case strings.HasSuffix(r.URL.Path, agentPanelBackupRunPath) && r.Method == http.MethodPost:
		return agentPanelBackupRunPath, "logs.panel_backup.run", bff.ApprovalRiskWrite, true
	case strings.HasSuffix(r.URL.Path, agentLogsLifecycleRunPath) && r.Method == http.MethodPost:
		return agentLogsLifecycleRunPath, "logs.lifecycle.run", bff.ApprovalRiskWrite, true
	case strings.HasSuffix(r.URL.Path, agentLogsLifecyclePath) && r.Method == http.MethodPut:
		return agentLogsLifecyclePath, "logs.lifecycle.write", bff.ApprovalRiskWrite, true
	}
	return "", "", "", false
}
