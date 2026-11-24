package api

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/core/invoke"
)

// maxInvokeBody caps the invoke payload at 1MB (01 §3.3). File uploads use a
// separate streaming endpoint, never this one.
const maxInvokeBody = 1 << 20

func (o Options) handleInvoke(w http.ResponseWriter, r *http.Request) {
	if o.Invoker == nil {
		writeJSON(w, http.StatusInternalServerError, invoke.Envelope{
			OK:    false,
			Error: &invoke.Error{Code: invoke.CodeInternal, Msg: "invoke is not wired"},
			Meta:  invoke.Meta{},
		})
		return
	}

	body := http.MaxBytesReader(w, r.Body, maxInvokeBody)
	var req invoke.Request
	// Decode regardless of Content-Type: curl sends no header by default and
	// the body is always JSON.
	if err := json.NewDecoder(body).Decode(&req); err != nil {
		writeJSON(w, invoke.StatusFor(invoke.CodeArgsInvalid), invoke.Envelope{
			OK: false,
			Error: &invoke.Error{
				Code: invoke.CodeArgsInvalid,
				Msg:  "invalid JSON body: " + err.Error(),
			},
			Meta: invoke.Meta{},
		})
		return
	}

	req.RequestID = middleware.GetReqID(r.Context())
	if user, ok := UserFrom(r.Context()); ok {
		req.Actor = user.Username
		req.Role = user.Role
	}
	env, status := o.Invoker.Invoke(r.Context(), req)
	writeJSON(w, status, env)
}
