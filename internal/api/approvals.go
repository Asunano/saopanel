package api

// Approval endpoints. They are generic on purpose: any module's write tool uses
// the same table, so M2 商店 and M3 站点 do not invent their own gate.
//
// The nonce is the one secret in the flow: it is what /api/invoke and /mcp
// spend. Only the creator of an approval ever sees it. The reads below are
// administrator-only and answer without the nonce, so no authenticated
// principal — not a viewer, not an operator, not a script key — can lift
// somebody else's nonce and spend it on their behalf.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"saopanel/internal/auth"
	"saopanel/internal/core/approval"
	"saopanel/pkg/tool"
)

// ApprovalService is the slice of approval.Service the transport needs.
type ApprovalService interface {
	Create(ctx context.Context, req approval.Request) (approval.Approval, error)
	Approve(ctx context.Context, id, by string) (approval.Approval, error)
	Reject(ctx context.Context, id, by, reason string) (approval.Approval, error)
	Get(ctx context.Context, id string) (approval.Approval, error)
	List(ctx context.Context, limit int) ([]approval.Approval, error)
}

type approvalCreateRequest struct {
	Tool   string          `json:"tool"`
	Args   json.RawMessage `json:"args,omitempty"`
	Reason string          `json:"reason,omitempty"`
	Risk   string          `json:"risk,omitempty"`
}

// approvalResponse is an approval row on the wire. It embeds the row and
// shadows the nonce, so the field is absent from the JSON instead of merely
// empty: a read must not carry a nonce at all. The create response fills the
// shadowed field, because the creator is the one who spends it.
type approvalResponse struct {
	approval.Approval
	Nonce string `json:"nonce,omitempty"`
}

// withoutNonce copies a row for a read and clears the secret on the copy.
// The stored row keeps its nonce: only the response loses it.
func withoutNonce(a approval.Approval) approvalResponse {
	a.Nonce = ""
	return approvalResponse{Approval: a}
}

// withoutNonces copies a list of rows for a read.
func withoutNonces(list []approval.Approval) []approvalResponse {
	if list == nil {
		return nil
	}
	out := make([]approvalResponse, len(list))
	for i, a := range list {
		out[i] = withoutNonce(a)
	}
	return out
}

func (o Options) handleApprovalCreate(w http.ResponseWriter, r *http.Request) {
	if o.Approvals == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "approvals are not wired")
		return
	}
	if !o.allowRisk(w, r, tool.RiskWrite) {
		return
	}
	var body approvalCreateRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxInvokeBody)).Decode(&body); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "invalid JSON body: "+err.Error())
		return
	}
	if strings.TrimSpace(body.Tool) == "" {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "tool is required")
		return
	}
	actor, _ := UserFrom(r.Context())
	a, err := o.Approvals.Create(r.Context(), approval.Request{
		Tool: body.Tool, ArgsHash: approval.HashArgs(body.Tool, body.Args),
		Risk: body.Risk, Actor: actor.Username, Reason: body.Reason,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	// The creator is the one who spends this approval, so this is the only
	// response that carries the nonce. It must not sit in a cache.
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, approvalResponse{Approval: a, Nonce: a.Nonce})
}

func (o Options) handleApprovalList(w http.ResponseWriter, r *http.Request) {
	if o.Approvals == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "approvals are not wired")
		return
	}
	list, err := o.Approvals.List(r.Context(), 100)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"approvals": withoutNonces(list)})
}

func (o Options) handleApprovalGet(w http.ResponseWriter, r *http.Request) {
	if o.Approvals == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "approvals are not wired")
		return
	}
	a, err := o.Approvals.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeApprovalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, withoutNonce(a))
}

func (o Options) handleApprovalDecide(approve bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if o.Approvals == nil {
			writeError(w, http.StatusServiceUnavailable, "internal", "approvals are not wired")
			return
		}
		if !o.allowRisk(w, r, tool.RiskWrite) {
			return
		}
		actor, _ := UserFrom(r.Context())
		var body struct {
			Reason string `json:"reason,omitempty"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body)
		id := chi.URLParam(r, "id")
		if approve {
			if target, err := o.Approvals.Get(r.Context(), id); err == nil && target.Risk == "destructive" {
				if !auth.IsAdmin(actor.Role) ||
					(actor.APIKey && !auth.AllowsDestructive(actor.Scopes)) {
					writeError(w, http.StatusForbidden, "admin_required",
						"only an administrator session may approve a destructive operation")
					return
				}
			}
		}
		var (
			a   approval.Approval
			err error
		)
		if approve {
			a, err = o.Approvals.Approve(r.Context(), id, actor.Username)
		} else {
			a, err = o.Approvals.Reject(r.Context(), id, actor.Username, body.Reason)
		}
		if err != nil {
			writeApprovalError(w, err)
			return
		}
		// The decision answers with the row, never with the nonce: an
		// approver may decide somebody else's approval, and that row is not
		// theirs to spend.
		writeJSON(w, http.StatusOK, withoutNonce(a))
	}
}

func writeApprovalError(w http.ResponseWriter, err error) {
	var coded interface{ Code() string }
	var ae *approval.Error
	switch {
	case errors.As(err, &ae):
		status := http.StatusConflict
		if ae.ErrCode == approval.CodeRequired {
			status = http.StatusForbidden
		}
		writeError(w, status, ae.ErrCode, ae.Error())
	case errors.As(err, &coded):
		writeError(w, http.StatusConflict, coded.Code(), err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
	}
}

func mountApprovals(r chi.Router, o Options) {
	r.Route("/approvals", func(r chi.Router) {
		r.Post("/", o.handleApprovalCreate)
		// A row carries the nonce that spends the approval, so reading one is
		// an administrator action: a viewer, an operator or a script key must
		// not learn a nonce it could spend on another principal's approval.
		// The create and the decision stay write-gated, because the write
		// flow needs them: the creator receives its own nonce and an operator
		// may decide an ordinary write.
		r.With(o.requireAdminSession).Get("/", o.handleApprovalList)
		r.With(o.requireAdminSession).Get("/{id}", o.handleApprovalGet)
		r.Post("/{id}/approve", o.handleApprovalDecide(true))
		r.Post("/{id}/reject", o.handleApprovalDecide(false))
	})
}
