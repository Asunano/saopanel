package api

// P8 chunked upload through the BFF.
//
// The synchronous /api/v1/files/upload buffers its whole body: 4 MiB by default
// and 64 MiB for that one path. A GB upload cannot travel that way. These
// routes mirror the agent's three-phase protocol and never buffer the data
// plane:
//
//   POST   /api/v1/files/uploads                       init (JSON metadata)
//   PUT    /api/v1/files/uploads/{id}/chunks/{index}   raw chunk, streamed
//   POST   /api/v1/files/uploads/{id}/complete         commit
//   DELETE /api/v1/files/uploads/{id}                  cancel
//
// The same four shapes serve /api/v1/images/uploads, where init binds
// kind/filename/size and spends docker.image.upload instead. One transport is
// shared because the browser's progress, retry and cancel logic must not fork;
// only the collection and the init tool id differ.
//
// Init carries the panel approval, because it is the call that binds the target
// metadata. Chunk and complete calls are authenticated and admin-gated but
// spend no approval: the session id returned by init is the authorisation,
// exactly as on the agent.
//
// Every route is mounted in both address shapes (/v1 and /nodes/{id}/v1) so a
// node-scoped UI and the home-node UI reach the same handler. The NodeID also
// travels as the BFF routing key, which is what makes the tunnel transport work
// without a loopback address.

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
)

const (
	// agentUploadsPath is the agent's file collection endpoint.
	agentUploadsPath = "/v1/files/uploads"
	// agentImageUploadsPath is the agent's image collection endpoint. It uses
	// the same wire protocol but its init carries docker.image.upload.
	agentImageUploadsPath = "/v1/images/uploads"
	// agentUploadJSONMax bounds the init metadata. It is not the data bound.
	agentUploadJSONMax = 64 << 10
	// agentUploadInitTimeout covers policy, the existing-target hash and the
	// session insert.
	agentUploadInitTimeout = 2 * time.Minute
	// agentUploadChunkTimeout is one 8 MiB chunk on a slow uplink. It also
	// extends the panel's own read deadline for the browser body.
	agentUploadChunkTimeout = 10 * time.Minute
	// agentUploadCompleteTimeout covers the agent's hash of the staged file
	// plus the pipeline copy into the target.
	agentUploadCompleteTimeout = 30 * time.Minute
	// agentUploadCancelTimeout is the delete of a session and its staging file.
	agentUploadCancelTimeout = 30 * time.Second
)

// agentUploadHeaders is the browser header whitelist of init. It is the write
// whitelist minus the body-bound ones that do not apply to a metadata call.
var agentUploadHeaders = []string{
	"If-None-Match", "If-Match", "Idempotency-Key", "Content-Type", "X-Request-Id", "Accept",
}

// agentUploadChunkHeaders is the chunk whitelist: a content type and a
// correlation id, never an approval header.
var agentUploadChunkHeaders = []string{"Content-Type", "X-Request-Id", "Accept"}

// agentUploadSurface binds one collection to the approval its init spends.
type agentUploadSurface struct {
	collection string
	tool       string
}

// agentUploadSurfaces are the two chunked transfers the panel proxies. The
// image surface is the same protocol because the browser transport, progress
// and cancel logic should not fork; only the tool id differs.
var agentUploadSurfaces = []agentUploadSurface{
	{collection: agentUploadsPath, tool: "files.upload"},
	{collection: agentImageUploadsPath, tool: "docker.image.upload"},
}

// agentUploadSurfaceFor picks the surface from the routed path. The handlers
// are mounted per collection, so exactly one of the two matches.
func agentUploadSurfaceFor(r *http.Request) agentUploadSurface {
	if strings.Contains(r.URL.Path, agentImageUploadsPath) {
		return agentUploadSurfaces[1]
	}
	return agentUploadSurfaces[0]
}

// imageUploadAllowed closes the image inbox while Docker management is off: a
// disabled panel must not stage image archives on a node it does not manage.
// The file surface keeps its own gates.
func (o Options) imageUploadAllowed(w http.ResponseWriter, r *http.Request) bool {
	if agentUploadSurfaceFor(r).collection != agentImageUploadsPath {
		return true
	}
	return o.dockerEnabledGate(w)
}

// mountAgentUploadRoutes registers both chunked surfaces in both address
// shapes. It runs before mountAgentReadRoutes so a static /uploads node wins
// over the /files/* and /images/* read catch-alls.
func mountAgentUploadRoutes(r chi.Router, o Options) {
	for _, surface := range agentUploadSurfaces {
		for _, base := range []string{"/nodes/{id}" + surface.collection, surface.collection} {
			r.HandleFunc(base, o.handleAgentUploadInit)
			r.HandleFunc(base+"/{uploadID}", o.handleAgentUploadCancel)
			r.HandleFunc(base+"/{uploadID}/complete", o.handleAgentUploadComplete)
			r.HandleFunc(base+"/{uploadID}/chunks/{index}", o.handleAgentUploadChunk)
		}
	}
}

// handleAgentUploadInit proxies the init of one collection. The metadata is
// small, so it is buffered to sign the approval over the exact bytes; the data
// plane below never is.
func (o Options) handleAgentUploadInit(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	if !o.imageUploadAllowed(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "only POST starts an upload")
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	body, ok := readBoundedBody(w, r, agentUploadJSONMax, "the upload metadata exceeds 64 KiB")
	if !ok {
		return
	}
	surface := agentUploadSurfaceFor(r)
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method: http.MethodPost, NodeID: id, Path: surface.collection,
		Header:    forwardAgentHeaders(r.Header, agentUploadHeaders),
		BodyBytes: body,
		Approval: &bff.ApprovalRequest{
			NodeID: id, Tool: surface.tool, Actor: agentWriteActor(r),
		},
		Timeout: agentUploadInitTimeout,
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

// handleAgentUploadChunk proxies one raw chunk. r.Body is handed to the BFF
// unread: the client's declared length is not needed, because the agent bounds
// the chunk by its session. No approval is minted.
func (o Options) handleAgentUploadChunk(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	if !o.imageUploadAllowed(w, r) {
		return
	}
	if r.Method != http.MethodPut {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "only PUT sends a chunk")
		return
	}
	uploadID, index, ok := agentUploadChunkParams(r)
	if !ok {
		writeError(w, http.StatusNotFound, "upload_not_found", "no such upload session")
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	extendPanelUploadDeadline(w, agentUploadChunkTimeout, 0)
	surface := agentUploadSurfaceFor(r)
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method: http.MethodPut, NodeID: id,
		Path:    surface.collection + "/" + uploadID + "/chunks/" + index,
		Header:  forwardAgentHeaders(r.Header, agentUploadChunkHeaders),
		Body:    r.Body,
		Timeout: agentUploadChunkTimeout,
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

// handleAgentUploadComplete proxies the commit. It has no body and spends no
// approval: the agent's session already carries the init decision. The
// response budget is the agent's request budget, not the 5s read default.
func (o Options) handleAgentUploadComplete(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	if !o.imageUploadAllowed(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "only POST completes an upload")
		return
	}
	uploadID := strings.TrimSpace(chi.URLParam(r, "uploadID"))
	if !validAgentUploadID(uploadID) {
		writeError(w, http.StatusNotFound, "upload_not_found", "no such upload session")
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	extendPanelUploadDeadline(w, 0, agentUploadCompleteTimeout)
	surface := agentUploadSurfaceFor(r)
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method: http.MethodPost, NodeID: id,
		Path:    surface.collection + "/" + uploadID + "/complete",
		Header:  forwardAgentHeaders(r.Header, agentUploadChunkHeaders),
		Timeout: agentUploadCompleteTimeout,
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

// handleAgentUploadCancel proxies DELETE /{id}. Cancelling an uncommitted
// upload is stop-loss, so no approval is minted.
func (o Options) handleAgentUploadCancel(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	if !o.imageUploadAllowed(w, r) {
		return
	}
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "only DELETE cancels an upload")
		return
	}
	uploadID := strings.TrimSpace(chi.URLParam(r, "uploadID"))
	if !validAgentUploadID(uploadID) {
		writeError(w, http.StatusNotFound, "upload_not_found", "no such upload session")
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	surface := agentUploadSurfaceFor(r)
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method: http.MethodDelete, NodeID: id,
		Path:    surface.collection + "/" + uploadID,
		Header:  forwardAgentHeaders(r.Header, agentUploadChunkHeaders),
		Timeout: agentUploadCancelTimeout,
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

// agentUploadChunkParams validates the session id and index before they are
// concatenated into an agent path. Both are closed alphabets: the id is the
// agent's 128-bit hex token and the index is decimal.
func agentUploadChunkParams(r *http.Request) (uploadID, index string, ok bool) {
	uploadID = strings.TrimSpace(chi.URLParam(r, "uploadID"))
	index = strings.TrimSpace(chi.URLParam(r, "index"))
	if !validAgentUploadID(uploadID) {
		return "", "", false
	}
	n, err := strconv.Atoi(index)
	if err != nil || n < 0 || len(index) > 9 {
		return "", "", false
	}
	return uploadID, strconv.Itoa(n), true
}

// validAgentUploadID accepts exactly the 32 lowercase hex characters the agent
// generates. A rejected value never reaches the BFF.
func validAgentUploadID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// extendPanelUploadDeadline raises the panel connection's deadline for a large
// chunk or a long commit. A ResponseWriter without support (httptest) reports
// ErrNotSupported; the configured server timeout then still applies.
func extendPanelUploadDeadline(w http.ResponseWriter, read, write time.Duration) {
	rc := http.NewResponseController(w)
	if read > 0 {
		_ = rc.SetReadDeadline(time.Now().Add(read))
	}
	if write > 0 {
		_ = rc.SetWriteDeadline(time.Now().Add(write))
	}
}
