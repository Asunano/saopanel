package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
	"saopanel/internal/core/nodehub"
)

// ClientKeySource is the panel-side trust list. The API depends on this narrow
// interface so the sync handler is testable without a database.
type ClientKeySource interface {
	ListClientKeys(ctx context.Context) ([]nodehub.ClientKey, error)
}

type syncKeyRecord struct {
	KID       string   `json:"kid"`
	ClientID  string   `json:"client_id"`
	PublicKey string   `json:"public_key"`
	Scopes    []string `json:"scopes"`
	NodeIDs   []string `json:"node_ids"`
	Enabled   bool     `json:"enabled"`
}

func mountClientKeysSyncRoutes(r chi.Router, o Options) {
	if o.ClientKeys == nil {
		return
	}
	r.Post("/nodes/{id}/client-keys/sync", o.handleClientKeysSync)
}

func (o Options) handleClientKeysSync(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	keys, err := o.ClientKeys.ListClientKeys(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "client_keys_unavailable", err.Error())
		return
	}
	records := make([]syncKeyRecord, 0, len(keys))
	for _, k := range keys {
		if k.RevokedAt.IsZero() && k.Enabled {
			records = append(records, syncKeyRecord{
				KID: k.Kid, ClientID: k.ClientID,
				PublicKey: base64.RawURLEncoding.EncodeToString(k.PublicKey),
				Scopes:    append([]string{}, k.Scopes...), NodeIDs: append([]string{}, k.NodeIDs...),
				Enabled: true,
			})
		}
	}
	raw, err := json.Marshal(records)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method: http.MethodPut, NodeID: id, Path: agentClientKeysPath,
		Header: nil, BodyBytes: raw,
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}
