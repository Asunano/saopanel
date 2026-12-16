package api

// Node identity management: one-shot enrollment tokens plus credential
// rotation and revocation. These endpoints only write panel-owned identity
// state; the agent's /agent handshake consumes it in P5a-1's later wiring.
//
// Every route is administrator-only and passes through the global CSRF
// middleware. Tokens appear in exactly one response and never in a log, audit
// row or URL.

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/nodehub"
	"saopanel/pkg/protocol"
)

const (
	// enrollmentTTLDefault is the out-of-band token lifetime an operator gets
	// when the request omits ttl_seconds.
	enrollmentTTLDefault = 24 * time.Hour
	// enrollmentTTLMin/Max keep a typo from minting a token that expires before
	// the installer can use it, or from leaving one valid for a month.
	enrollmentTTLMin = 5 * time.Minute
	enrollmentTTLMax = 7 * 24 * time.Hour
)

// NodeIdentityAdmin is the identity half of the registry. It is separate from
// NodeAdmin so a read-only hub fake still serves GET /api/nodes while these
// endpoints answer 503 when a build wires no registry.
type NodeIdentityAdmin interface {
	NodeAdmin
	EnrollNode(ctx context.Context, nodeID, name string, labels map[string]string,
		ttl time.Duration, createdBy string) (string, nodehub.Enrollment, error)
	RotateNodeCredential(ctx context.Context, nodeID string) (string, nodehub.Credential, error)
	RevokeNode(ctx context.Context, nodeID string) error
}

type nodeEnrollRequest struct {
	NodeID     string            `json:"node_id"`
	Name       string            `json:"name"`
	Labels     map[string]string `json:"labels"`
	TTLSeconds int               `json:"ttl_seconds"`
}

type nodeEnrollResponse struct {
	EnrollmentID string `json:"enrollment_id"`
	Token        string `json:"token"`
	NodeID       string `json:"node_id"`
	ExpiresAt    string `json:"expires_at"`
}

type nodeRotateResponse struct {
	Token  string `json:"token"`
	Prefix string `json:"prefix"`
	Epoch  int    `json:"epoch"`
	NodeID string `json:"node_id"`
}

// mountNodes mounts the whole /nodes surface. It stays one call in mountAPI so
// the router table does not grow a line per phase.
func mountNodes(r chi.Router, o Options) {
	mountNodeRoutes(r, o)
	mountNodeIdentityRoutes(r, o)
}

// mountNodeIdentityRoutes adds the P5a-2 management endpoints. They share the
// /nodes prefix but not the legacy CRUD handlers; DELETE stays with the
// existing retire route.
func mountNodeIdentityRoutes(r chi.Router, o Options) {
	r.With(o.requireAdminSession).Post("/nodes/enroll", o.handleNodeEnroll)
	r.With(o.requireAdminSession).Post("/nodes/{id}/rotate", o.handleNodeRotate)
	r.With(o.requireAdminSession).Post("/nodes/{id}/revoke", o.handleNodeRevoke)
}

func (o Options) nodeIdentityAdmin() (NodeIdentityAdmin, bool) {
	admin, ok := o.Nodes.(NodeIdentityAdmin)
	return admin, ok
}

// handleNodeEnroll mints a single-use enrollment token. The plaintext returns
// once in the body; the database keeps only its SHA-256 and display prefix.
func (o Options) handleNodeEnroll(w http.ResponseWriter, r *http.Request) {
	admin, ok := o.nodeIdentityAdmin()
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "internal", "node registry is not wired")
		return
	}
	var req nodeEnrollRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "invalid request body")
		return
	}
	id, err := protocol.NormalizeNodeID(req.NodeID)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_node_id", "node_id is invalid")
		return
	}
	ttl, ok := enrollmentTTL(req.TTLSeconds)
	if !ok {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid",
			"ttl_seconds must be between 300 and 604800")
		return
	}
	token, enrollment, err := admin.EnrollNode(r.Context(), id, strings.TrimSpace(req.Name),
		req.Labels, ttl, actorName(r))
	if err != nil {
		switch {
		case errors.Is(err, nodehub.ErrRegistryDisabled):
			writeError(w, http.StatusServiceUnavailable, "internal", "node registry is not wired")
		default:
			writeError(w, http.StatusInternalServerError, "internal", "cannot create enrollment")
		}
		return
	}
	emitNodeIdentityAudit(r, "node.enrollment.created", map[string]any{
		"enrollment_id": enrollment.ID,
		"node_id":       enrollment.NodeID,
		"expires_at":    enrollment.ExpiresAt.UTC().Format(time.RFC3339),
		"ttl_seconds":   int(ttl / time.Second),
	})
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, nodeEnrollResponse{
		EnrollmentID: enrollment.ID,
		Token:        token,
		NodeID:       enrollment.NodeID,
		ExpiresAt:    enrollment.ExpiresAt.UTC().Format(time.RFC3339),
	})
}

// handleNodeRotate issues the next credential generation. The plaintext is
// only in this response; the audit row records the epoch and public prefix.
func (o Options) handleNodeRotate(w http.ResponseWriter, r *http.Request) {
	admin, ok := o.nodeIdentityAdmin()
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "internal", "node registry is not wired")
		return
	}
	id, err := protocol.NormalizeNodeID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "node_not_found", "no such node")
		return
	}
	token, cred, err := admin.RotateNodeCredential(r.Context(), id)
	if err != nil {
		switch {
		case errors.Is(err, nodehub.ErrNodeNotFound):
			writeError(w, http.StatusNotFound, "node_not_found", "no such node")
		case errors.Is(err, nodehub.ErrNodeRevoked):
			writeError(w, http.StatusForbidden, "node_revoked", "a revoked node cannot rotate its credential")
		case errors.Is(err, nodehub.ErrNodeRetired):
			writeError(w, http.StatusConflict, "node_retired", "a retired node has no credential to rotate")
		case errors.Is(err, nodehub.ErrRegistryDisabled):
			writeError(w, http.StatusServiceUnavailable, "internal", "node registry is not wired")
		default:
			writeError(w, http.StatusInternalServerError, "internal", "cannot rotate credential")
		}
		return
	}
	emitNodeIdentityAudit(r, "node.credential.rotated", map[string]any{
		"node_id": id, "epoch": cred.Epoch, "prefix": cred.Prefix,
	})
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, nodeRotateResponse{
		Token: token, Prefix: cred.Prefix, Epoch: cred.Epoch, NodeID: cred.NodeID,
	})
}

// handleNodeRevoke revokes every credential generation, marks the row revoked
// and closes any live WebSocket. No secret is echoed or audited.
func (o Options) handleNodeRevoke(w http.ResponseWriter, r *http.Request) {
	admin, ok := o.nodeIdentityAdmin()
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "internal", "node registry is not wired")
		return
	}
	id, err := protocol.NormalizeNodeID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "node_not_found", "no such node")
		return
	}
	if err := admin.RevokeNode(r.Context(), id); err != nil {
		switch {
		case errors.Is(err, nodehub.ErrNodeNotFound):
			writeError(w, http.StatusNotFound, "node_not_found", "no such node")
		case errors.Is(err, nodehub.ErrNodeRetired):
			writeError(w, http.StatusConflict, "node_retired", "a retired node is already terminal")
		case errors.Is(err, nodehub.ErrRegistryDisabled):
			writeError(w, http.StatusServiceUnavailable, "internal", "node registry is not wired")
		default:
			writeError(w, http.StatusInternalServerError, "internal", "cannot revoke node")
		}
		return
	}
	emitNodeIdentityAudit(r, "node.revoked", map[string]any{"node_id": id})
	w.WriteHeader(http.StatusNoContent)
}

// enrollmentTTL applies the API default and range. 0 means "omitted"; every
// explicit value outside 5m..7d is refused rather than clamped.
func enrollmentTTL(seconds int) (time.Duration, bool) {
	if seconds == 0 {
		return enrollmentTTLDefault, true
	}
	ttl := time.Duration(seconds) * time.Second
	if ttl < enrollmentTTLMin || ttl > enrollmentTTLMax {
		return 0, false
	}
	return ttl, true
}

func actorName(r *http.Request) string {
	if u, ok := UserFrom(r.Context()); ok {
		return u.Username
	}
	return ""
}

// emitNodeIdentityAudit records the fact, never the secret. Extra is written
// by every sink, so a token must not be added to it under any key.
func emitNodeIdentityAudit(r *http.Request, event string, extra map[string]any) {
	audit.Emit(r.Context(), audit.Event{
		Event: event, Actor: actorName(r), Module: "nodes", Extra: extra,
	})
}
