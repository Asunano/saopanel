package api

// P4d-5c: the BFF half of the database archive byte routes. The catalogue reads
// are the generic agent read proxy and the seven mutations are
// nodes_database_write.go; these two routes are exact because the agent serves
// them as exact routes too — a download streams a file body, and a restore
// queues a destructive job — so neither may fall into a buffered read or mint
// an approval for another database action.
//
// Both address shapes are mounted: the explicit node and the persisted home.
// Node resolution, the no-home 409 and the agent's 401 -> 503 mapping are the
// read proxy's (nodes_proxy.go); the download reuses the file download
// whitelists (nodes_download.go) because the agent answers it with the same
// headers a file server sends.

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
)

const (
	// The two action words the agent accepts after a backup id.
	agentDatabaseBackupDownloadAction = "download"
	agentDatabaseBackupRestoreAction  = "restore"

	// agentDatabaseRestoreTool is the approval tool the agent's restore route
	// checks. A restore replaces the live schema, so its risk is destructive.
	agentDatabaseRestoreTool = "database.restore"
)

// mountAgentDatabaseBackupRoutes mounts the download and the restore in both
// address shapes. The handlers answer the method check themselves, so a write
// on the download (or a read on the restore) is a 405 from this exact route
// instead of a buffered read or another database write.
func mountAgentDatabaseBackupRoutes(r chi.Router, o Options) {
	for _, prefix := range []string{"/nodes/{id}/v1/database/backups/", "/v1/database/backups/"} {
		download := prefix + "{backup}/" + agentDatabaseBackupDownloadAction
		restore := prefix + "{backup}/" + agentDatabaseBackupRestoreAction
		r.HandleFunc(download, o.handleAgentDatabaseBackupDownload)
		r.HandleFunc(restore, o.handleAgentDatabaseBackupRestore)
		// An action word is a leaf: anything below it names no agent route, so
		// it is a 405 here rather than a buffered read of a made-up path.
		for _, path := range []string{download, restore} {
			r.HandleFunc(path+"/*", handleAgentDatabaseBackupSubpath)
		}
	}
}

// handleAgentDatabaseBackupSubpath refuses a path below the download or restore
// leaf. Neither agent route has a sub-resource, and a GET there must not fall
// into the generic database read proxy.
func handleAgentDatabaseBackupSubpath(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
		"the database backup action has no sub-resources")
}

// handleAgentDatabaseBackupDownload proxies GET/HEAD
// /v1/database/backups/{id}/download and hands the body on unread: a dump may
// be hundreds of megabytes, and buffering it would hit the BFF's read limit.
// Only the range and the one validator cross inward; the response keeps the
// file headers the browser needs to name and resume the archive.
func (o Options) handleAgentDatabaseBackupDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only GET and HEAD are supported here")
		return
	}
	agentPath, ok := agentDatabaseBackupActionPath(r, agentDatabaseBackupDownloadAction)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"the backup id must be one path segment")
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	client, ok := o.streamBFF()
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "agent_api_unavailable",
			"the panel BFF cannot open a stream")
		return
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := client.Stream(ctx, addr, bff.ProxyRequest{
		Method:   r.Method,
		NodeID:   id,
		Path:     agentPath,
		RawQuery: r.URL.RawQuery,
		Header:   forwardAgentHeaders(r.Header, agentDownloadHeaders),
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	if resp.Body == nil {
		writeError(w, http.StatusBadGateway, "proxy_failed",
			"the node agent download has no body")
		return
	}
	defer func() { _ = resp.Body.Close() }()
	o.copyAgentDownload(w, r, id, resp)
}

// handleAgentDatabaseBackupRestore proxies POST
// /v1/database/backups/{id}/restore. The body (the confirm field) is buffered
// only so the approval hash can cover exactly those bytes; the agent compares
// the value with the id its route targets. The agent's 202 reaches the browser
// unchanged.
func (o Options) handleAgentDatabaseBackupRestore(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only POST is supported here")
		return
	}
	agentPath, ok := agentDatabaseBackupActionPath(r, agentDatabaseBackupRestoreAction)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"the backup id must be one path segment")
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
		RawQuery:  r.URL.RawQuery,
		Header:    forwardAgentHeaders(r.Header, agentWriteHeaders),
		BodyBytes: body,
		Approval: &bff.ApprovalRequest{
			NodeID: id, Tool: agentDatabaseRestoreTool,
			Risk: bff.ApprovalRiskDestructive, Actor: agentWriteActor(r),
		},
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

// agentDatabaseBackupActionPath rebuilds the exact agent route from the panel
// wildcard. The id rule is the database surface's one-segment rule: a decoded
// slash, a dot segment or a query/fragment byte would build a different agent
// target, so it is a 405 before an approval exists.
func agentDatabaseBackupActionPath(r *http.Request, action string) (string, bool) {
	id, ok := agentDatabaseID(chi.URLParam(r, "backup"), r.URL.RawPath != "")
	if !ok {
		return "", false
	}
	return agentDatabaseBackups + "/" + id + "/" + action, true
}
