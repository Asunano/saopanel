package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
)

const agentClientKeysPath = "/v1/client-keys"

// mountAgentClientKeysRoutes exposes the node-scoped trust deployment path.
// It is static-admin only at the agent; the panel adds its own admin gate.
func mountAgentClientKeysRoutes(r chi.Router, o Options) {
	r.Get("/nodes/{id}"+agentClientKeysPath, o.handleAgentClientKeys)
	r.Put("/nodes/{id}"+agentClientKeysPath, o.handleAgentClientKeys)
}

func (o Options) handleAgentClientKeys(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	var body []byte
	var ok bool
	if r.Method == http.MethodPut {
		body, ok = readAgentWriteBody(w, r)
		if !ok {
			return
		}
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method:    r.Method,
		NodeID:    id,
		Path:      agentClientKeysPath,
		Header:    forwardAgentHeaders(r.Header, agentWriteHeaders),
		BodyBytes: body,
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}
