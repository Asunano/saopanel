package api

// P4a-8: the Docker image export pair on the panel side. POST
// /api/v1/images/save creates one tar on the node and returns its download
// name; GET /api/v1/images/exports/{name}/download streams that tar back. Both
// routes are exact because a save mints an approval and a download streams a
// file body: neither may fall into the buffered image read proxy, whose 4 MiB
// response bound and 5s budget would truncate a real image archive.
//
// The save is docker.image (write), like tagging: it writes a local file and
// never mutates an image. The download is a read, so it carries no approval,
// but it is still administrator-only and behind docker.enabled like the save.
// Node resolution, the no-home 409 and the agent's 401 -> 503 mapping are the
// read proxy's (nodes_proxy.go); the response headers reuse the file download
// whitelist (nodes_download.go), which is the same shape the agent serves.

import (
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

const (
	// agentDockerImageSavePath is the agent's export-creation route.
	agentDockerImageSavePath = "/v1/images/save"
	// agentDockerImageSaveTool is the approval id the agent checks for save.
	// Saving writes a file, so the risk class is write.
	agentDockerImageSaveTool = "docker.image"
	// agentDockerExportsPath is the agent's export directory namespace.
	agentDockerExportsPath = "/v1/images/exports"
	// agentDockerExportAction is the download leaf.
	agentDockerExportAction = "download"
)

// agentDockerImageSaveTimeout is the panel budget for creating one export tar.
// `docker save` is size-proportional (a 173 MB image produced a 58 MB tar in
// 1.4s; a multi-GB image does not fit 5s), so the panel uses the agent's own
// 5-minute save budget plus one margin instead of the 5s default.
var agentDockerImageSaveTimeout = dockerctl.Timeout(protocol.DockerActionImageSave) + dockerAgentWriteMargin

// mountAgentDockerExportRoutes mounts the save and the export download in both
// address shapes. The handlers answer the method check themselves, so a write
// on the download (or a read on the save) is a 405 from this exact route
// instead of a buffered read or another image write.
func mountAgentDockerExportRoutes(r chi.Router, o Options) {
	for _, prefix := range []string{"/nodes/{id}/v1/images", "/v1/images"} {
		r.HandleFunc(prefix+"/save", o.handleAgentDockerImageSave)
		// The wildcard claims the whole export namespace. The handler accepts
		// exactly <name>/download; a malformed shape is a 405 here instead of
		// falling into the image read proxy.
		r.HandleFunc(prefix+"/exports/*", o.handleAgentDockerExportDownload)
	}
}

// handleAgentDockerImageSave proxies POST /api/v1/images/save. It buffers at
// most 4 MiB so an oversize body is a 413 before an approval is minted; the
// bytes are forwarded exactly because the approval hash binds them.
func (o Options) handleAgentDockerImageSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only POST is supported here")
		return
	}
	if !o.adminOK(w, r) {
		return
	}
	if !o.dockerEnabledGate(w) {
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
	if o.BFF == nil {
		writeError(w, http.StatusServiceUnavailable, "agent_api_unavailable",
			"the node agent API is unavailable")
		return
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method:    http.MethodPost,
		NodeID:    id,
		Path:      agentDockerImageSavePath,
		RawQuery:  r.URL.RawQuery,
		Header:    forwardAgentHeaders(r.Header, agentWriteHeaders),
		Timeout:   agentDockerImageSaveTimeout,
		BodyBytes: body,
		Approval: &bff.ApprovalRequest{
			NodeID: id, Tool: agentDockerImageSaveTool,
			Risk: bff.ApprovalRiskWrite, Actor: agentWriteActor(r),
		},
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

// handleAgentDockerExportDownload proxies GET/HEAD
// /api/v1/images/exports/{name}/download and hands the body on unread. A
// download is a read, so it mints no approval; only the range and the one
// validator cross inward. It is still an administrator's Docker surface: the
// admin and docker.enabled gates run before the node is resolved, exactly as
// on the save, so a viewer or a disabled panel opens no stream at all.
func (o Options) handleAgentDockerExportDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only GET and HEAD are supported here")
		return
	}
	if !o.adminOK(w, r) {
		return
	}
	if !o.dockerEnabledGate(w) {
		return
	}
	agentPath, ok := agentDockerExportDownloadPath(r)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"the export name must be one path segment followed by download")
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

// agentDockerExportDownloadPath rebuilds /v1/images/exports/{name}/download
// from the wildcard. The wildcard is the escaped request tail, so a name that
// arrived percent-encoded is decoded exactly once; a slash, a dot segment or a
// control character names no export and never reaches the BFF.
func agentDockerExportDownloadPath(r *http.Request) (string, bool) {
	rest := chi.URLParam(r, "*")
	segment, ok := strings.CutSuffix(rest, "/"+agentDockerExportAction)
	if !ok || segment == "" || strings.Contains(segment, "/") {
		return "", false
	}
	name, ok := agentDockerExportName(segment, r.URL.RawPath != "")
	if !ok {
		return "", false
	}
	return agentDockerExportsPath + "/" + name + "/" + agentDockerExportAction, true
}

// agentDockerExportName decodes one export name. It is the panel-side twin of
// the agent's rule: one segment, no slash or backslash, no dot segment and no
// control character. The agent re-checks the name against its export directory.
func agentDockerExportName(segment string, escaped bool) (string, bool) {
	name := segment
	if escaped {
		decoded, err := url.PathUnescape(segment)
		if err != nil {
			return "", false
		}
		name = decoded
	}
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\") {
		return "", false
	}
	for _, c := range name {
		if unicode.IsControl(c) || c == '\uFFFD' {
			return "", false
		}
	}
	return name, true
}
