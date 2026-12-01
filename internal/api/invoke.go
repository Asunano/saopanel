package api

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/nodehub"
	"saopanel/pkg/protocol"
)

// maxInvokeBody caps the invoke payload at 1MB (01 §3.3). File uploads use a
// separate streaming endpoint, never this one.
const maxInvokeBody = 1 << 20

type invokePayload struct {
	Tool     string          `json:"tool"`
	Args     json.RawMessage `json:"args,omitempty"`
	Approval string          `json:"approval,omitempty"`
	NodeID   string          `json:"node_id,omitempty"`
}

func (o Options) handleInvoke(w http.ResponseWriter, r *http.Request) {
	o.serveInvoke(w, r, "")
}

// handleNodeInvoke is the path-addressed equivalent of /api/invoke with
// node_id in the body.
func (o Options) handleNodeInvoke(w http.ResponseWriter, r *http.Request) {
	o.serveInvoke(w, r, chi.URLParam(r, "id"))
}

func (o Options) serveInvoke(w http.ResponseWriter, r *http.Request, pathNode string) {
	if o.Invoker == nil {
		writeJSON(w, http.StatusInternalServerError, invoke.Envelope{
			OK:    false,
			Error: &invoke.Error{Code: invoke.CodeInternal, Msg: "invoke is not wired"},
			Meta:  invoke.Meta{},
		})
		return
	}

	reqID := middleware.GetReqID(r.Context())
	body := http.MaxBytesReader(w, r.Body, maxInvokeBody)
	var payload invokePayload
	// Decode regardless of Content-Type: curl sends no header by default and
	// the body is always JSON.
	if err := json.NewDecoder(body).Decode(&payload); err != nil {
		msg := "invalid JSON body: " + err.Error()
		emitInvokeAudit(r, "", "", invoke.CodeArgsInvalid, reqID)
		writeInvokeFailure(w, invoke.StatusFor(invoke.CodeArgsInvalid),
			invoke.CodeArgsInvalid, msg, "", reqID)
		return
	}

	node, code, msg := selectInvokeNode(pathNode, payload.NodeID)
	if code != "" {
		emitInvokeAudit(r, payload.Tool, "", code, reqID)
		writeInvokeFailure(w, invoke.StatusFor(code), code, msg, payload.Tool, reqID)
		return
	}
	if node != "" {
		if status, code, msg := o.checkInvokeNode(node); code != "" {
			emitInvokeAudit(r, payload.Tool, node, code, reqID)
			writeInvokeFailure(w, status, code, msg, payload.Tool, reqID)
			return
		}
		r = r.WithContext(nodehub.WithNodeID(r.Context(), node))
	}

	req := invoke.Request{
		Tool: payload.Tool, Args: payload.Args, Approval: payload.Approval,
		RequestID: reqID,
	}
	if user, ok := UserFrom(r.Context()); ok {
		req.Actor = user.Username
		req.Role = user.Role
		req.APIKey = user.APIKey
		req.Scopes = user.Scopes
	}
	env, status := o.Invoker.Invoke(r.Context(), req)
	if node != "" {
		status = selectedInvokeStatus(env, status)
	}
	code = ""
	if env.Error != nil {
		code = env.Error.Code
	}
	emitInvokeAudit(r, req.Tool, node, code, req.RequestID)
	writeJSON(w, status, env)
}

// selectInvokeNode applies the body/path precedence rules and validates the
// selector before any tool sees it. A path node wins only when the body agrees.
func selectInvokeNode(pathNode, bodyNode string) (string, string, string) {
	pathID, err := normalizeOptionalNode(pathNode)
	if err != nil {
		return "", invoke.CodeArgsInvalid, "path node id: " + err.Error()
	}
	bodyID, err := normalizeOptionalNode(bodyNode)
	if err != nil {
		return "", invoke.CodeArgsInvalid, "node_id: " + err.Error()
	}
	if pathID != "" && bodyID != "" && pathID != bodyID {
		return "", invoke.CodeArgsInvalid, "node_id does not match the path node"
	}
	if pathID != "" {
		return pathID, "", ""
	}
	return bodyID, "", ""
}

func normalizeOptionalNode(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	return protocol.NormalizeNodeID(raw)
}

// checkInvokeNode answers unknown and offline before a tool runs. CallNode
// repeats the liveness check, so the socket race still cannot fall back.
func (o Options) checkInvokeNode(id string) (int, string, string) {
	if o.Nodes == nil {
		return http.StatusServiceUnavailable, invoke.CodeInternal, "node hub is not wired"
	}
	for _, n := range o.Nodes.List() {
		if n.ID != id {
			continue
		}
		if n.Status != "online" {
			return http.StatusConflict, invoke.CodeNodeOffline, "node " + id + " is offline"
		}
		return 0, "", ""
	}
	return http.StatusNotFound, protocol.CodeNodeNotFound, "no such node: " + id
}

func selectedInvokeStatus(env invoke.Envelope, status int) int {
	if env.Error == nil {
		return status
	}
	switch env.Error.Code {
	case protocol.CodeNodeNotFound:
		return http.StatusNotFound
	case protocol.CodeNodeOffline:
		return http.StatusConflict
	default:
		return status
	}
}

func emitInvokeAudit(r *http.Request, tool, node, code, requestID string) {
	actor := ""
	if user, ok := UserFrom(r.Context()); ok {
		actor = user.Username
	}
	extra := map[string]any{"request_id": requestID, "ok": code == ""}
	if node != "" {
		extra["node_id"] = node
	}
	if code != "" {
		extra["code"] = code
	}
	audit.Emit(r.Context(), audit.Event{
		Event: "invoke", Actor: actor, Tool: tool, Extra: extra,
	})
}

func writeInvokeFailure(w http.ResponseWriter, status int, code, msg, tool, requestID string) {
	writeJSON(w, status, invoke.Envelope{
		OK:    false,
		Error: &invoke.Error{Code: code, Msg: msg},
		Meta:  invoke.Meta{Tool: tool, RequestID: requestID},
	})
}
