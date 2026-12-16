package api

// P8-4b2 admin force takeover of a node's writer lease. This is the only route
// that may move a live lease: the repository bumps the epoch, so the previous
// holder's renew/release stops matching, and it records actor plus previous and
// new holder on the audit sink. The route therefore needs both an interactive
// administrator and a typed confirmation, and it never trusts the client for
// the new holder: the panel uses its own configured identity.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"saopanel/internal/core/nodehub"
)

const (
	// writerLeaseForceTTL matches the normal lease TTL (docs/plan/20 §10.5).
	// A takeover grants a full window rather than the remainder of the old
	// holder's lease, because the new holder must start renewing immediately.
	writerLeaseForceTTL = 90 * time.Second
	// writerLeaseForceBody bounds the confirmation body. It is one field.
	writerLeaseForceBody = 4096
)

// WriterLeaseForcer is the one mutating surface a force takeover needs. Kept
// apart from NodeAdmin so a read-only fake or a build without the registry
// answers 503 instead of pretending to take over.
type WriterLeaseForcer interface {
	ForceWriterLease(ctx context.Context, nodeID, panelID string, ttl time.Duration, actor string) (nodehub.WriterLease, error)
}

// nodeWriterLeaseForceRequest is the typed confirmation: confirm must repeat the
// node id. The new holder is deliberately absent; a client-supplied holder
// would let an admin claim ownership on behalf of another panel.
type nodeWriterLeaseForceRequest struct {
	Confirm string `json:"confirm"`
}

// nodeWriterLeaseForceResponse is the lease after the takeover. It carries no
// node view so the browser can distinguish "the lease moved" from a full node
// refresh it triggers afterwards.
type nodeWriterLeaseForceResponse struct {
	Lease nodeWriterLeaseJSON `json:"lease"`
}

type nodeWriterLeaseJSON struct {
	NodeID        string `json:"node_id"`
	HolderPanelID string `json:"holder_panel_id"`
	Epoch         int64  `json:"epoch"`
	ExpiresAt     string `json:"expires_at"`
}

func (o Options) handleNodeWriterLeaseForce(w http.ResponseWriter, r *http.Request) {
	if _, ok := o.nodeAdmin(); !ok {
		writeError(w, http.StatusServiceUnavailable, "internal", "node registry is not wired")
		return
	}
	forcer, ok := o.Nodes.(WriterLeaseForcer)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "internal", "writer lease is not wired")
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		writeError(w, http.StatusNotFound, "node_not_found", "no such node")
		return
	}
	confirm, code, message := readForceConfirm(w, r)
	if code != "" {
		writeError(w, http.StatusUnprocessableEntity, code, message)
		return
	}
	if confirm != id {
		writeError(w, http.StatusUnprocessableEntity, "confirm_mismatch", "confirm must repeat the node id")
		return
	}
	if strings.TrimSpace(o.PanelID) == "" {
		writeError(w, http.StatusServiceUnavailable, "internal", "panel identity is not configured")
		return
	}
	lease, err := forcer.ForceWriterLease(r.Context(), id, o.PanelID, writerLeaseForceTTL, actorName(r))
	if err != nil {
		writeForceLeaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, nodeWriterLeaseForceResponse{
		Lease: nodeWriterLeaseJSON{
			NodeID:        lease.NodeID,
			HolderPanelID: lease.HolderPanelID,
			Epoch:         lease.Epoch,
			ExpiresAt:     lease.ExpiresAt.UTC().Format(time.RFC3339),
		},
	})
}

// readForceConfirm decodes the typed confirmation. A missing field is a 422
// rather than a 400: the request is well-formed, it just did not confirm the
// destructive intent.
func readForceConfirm(w http.ResponseWriter, r *http.Request) (string, string, string) {
	var req nodeWriterLeaseForceRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, writerLeaseForceBody))
	if err := dec.Decode(&req); err != nil {
		return "", "invalid_json", "invalid request body"
	}
	confirm := strings.TrimSpace(req.Confirm)
	if confirm == "" {
		return "", "confirm_required", "confirm must repeat the node id"
	}
	return confirm, "", ""
}

func writeForceLeaseError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, nodehub.ErrNodeNotFound):
		writeError(w, http.StatusNotFound, "node_not_found", "no such node")
	case errors.Is(err, nodehub.ErrRegistryDisabled):
		writeError(w, http.StatusServiceUnavailable, "internal", "node registry is not wired")
	default:
		// ErrInvalidLeaseTTL and ErrPanelIDRequired are policy/wiring bugs, not
		// caller input: the TTL is fixed here and the holder comes from config.
		// Neither is fixed by retrying, so both fail loudly.
		writeError(w, http.StatusInternalServerError, "internal", "cannot take over node write lease")
	}
}
