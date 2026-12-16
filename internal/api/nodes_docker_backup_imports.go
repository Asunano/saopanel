package api

// P12-3 BFF: project bundle imports on the panel side. The panel never stages
// the archive; the chunk body is handed to the BFF unread and the import id is
// the only handle it forwards. Init mints docker.backup (the upload writes
// agent staging bytes and binds the metadata), complete and cancel are
// authorised by the session id, and restore mints docker.backup.restore.

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
)

const (
	// agentDockerBackupImports is the agent's import collection.
	agentDockerBackupImports = "/v1/docker/backups/imports"
	// agentBackupImportJSONMax bounds the init/complete metadata, not the data.
	agentBackupImportJSONMax         = 64 << 10
	agentBackupImportInitTimeout     = 2 * time.Minute
	agentBackupImportChunkTimeout    = 10 * time.Minute
	agentBackupImportCompleteTimeout = 40 * time.Minute
	agentBackupImportRestoreTimeout  = agentDockerBackupExportTimeout
	agentBackupImportCancelTimeout   = 30 * time.Second
)

type agentBackupImportRoute struct {
	kind  string
	id    string
	index string
}

// agentBackupImportPath parses the wildcard after /v1/docker/backups into the
// import shapes. A decoded slash or dot segment never becomes a path.
func agentBackupImportPath(r *http.Request) (agentBackupImportRoute, bool) {
	rest := chi.URLParam(r, "*")
	if !strings.HasPrefix(rest, "imports") {
		return agentBackupImportRoute{}, false
	}
	trimmed, ok := strings.CutPrefix(rest, "imports")
	if !ok || (trimmed != "" && !strings.HasPrefix(trimmed, "/")) {
		return agentBackupImportRoute{}, false
	}
	trimmed = strings.TrimPrefix(trimmed, "/")
	if trimmed == "" {
		return agentBackupImportRoute{kind: "init"}, true
	}
	parts := strings.Split(trimmed, "/")
	escaped := r.URL.RawPath != ""
	for i := range parts {
		value, ok := agentBackupImportSegment(parts[i], escaped)
		if !ok {
			return agentBackupImportRoute{}, false
		}
		parts[i] = value
	}
	return agentBackupImportShape(parts)
}

func agentBackupImportShape(parts []string) (agentBackupImportRoute, bool) {
	switch {
	case len(parts) == 1 && validAgentUploadID(parts[0]):
		return agentBackupImportRoute{kind: "session", id: parts[0]}, true
	case len(parts) == 2 && validAgentUploadID(parts[0]) && parts[1] == "complete":
		return agentBackupImportRoute{kind: "complete", id: parts[0]}, true
	case len(parts) == 2 && validAgentUploadID(parts[0]) && parts[1] == "restore":
		return agentBackupImportRoute{kind: "restore", id: parts[0]}, true
	case len(parts) == 3 && validAgentUploadID(parts[0]) && parts[1] == "chunks":
		return agentBackupImportRoute{kind: "chunk", id: parts[0], index: parts[2]}, true
	default:
		return agentBackupImportRoute{}, false
	}
}

func validBackupImportIndex(raw string) bool {
	value, err := strconv.Atoi(raw)
	return err == nil && value >= 0 && value <= 1<<30
}

func agentBackupImportSegment(raw string, escaped bool) (string, bool) {
	value := raw
	if escaped {
		decoded, err := url.PathUnescape(raw)
		if err != nil {
			return "", false
		}
		value = decoded
	}
	if value == "" || value == "." || value == ".." || strings.ContainsAny(value, `/\?#`) {
		return "", false
	}
	for _, ch := range value {
		if unicode.IsControl(ch) || ch == '\uFFFD' {
			return "", false
		}
	}
	return value, true
}

// handleAgentDockerBackupImport dispatches one import request. It reports
// false when the shape is not an import, so the caller keeps the project
// routes.
func (o Options) handleAgentDockerBackupImport(w http.ResponseWriter, r *http.Request) bool {
	route, ok := agentBackupImportPath(r)
	if !ok {
		return false
	}
	if !o.adminOK(w, r) {
		return true
	}
	if !o.dockerEnabledGate(w) {
		return true
	}
	switch route.kind {
	case "init":
		o.proxyBackupImportInit(w, r)
	case "session":
		o.proxyBackupImportSession(w, r, route.id)
	case "chunk":
		o.proxyBackupImportChunk(w, r, route.id, route.index)
	case "complete":
		o.proxyBackupImportComplete(w, r, route.id)
	case "restore":
		o.proxyBackupImportRestore(w, r, route.id)
	}
	return true
}

func (o Options) proxyBackupImportInit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "only POST starts an import")
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	body, ok := readBoundedBody(w, r, agentBackupImportJSONMax, "the import metadata exceeds 64 KiB")
	if !ok {
		return
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method: http.MethodPost, NodeID: id, Path: agentDockerBackupImports,
		Header:    forwardAgentHeaders(r.Header, agentWriteHeaders),
		BodyBytes: body,
		Approval: &bff.ApprovalRequest{
			NodeID: id, Tool: agentDockerBackupTool,
			Risk: bff.ApprovalRiskWrite, Actor: agentWriteActor(r),
		},
		Timeout: agentBackupImportInitTimeout,
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

func (o Options) proxyBackupImportSession(w http.ResponseWriter, r *http.Request, importID string) {
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	if r.Method == http.MethodDelete {
		resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
			Method: http.MethodDelete, NodeID: id,
			Path:    agentDockerBackupImports + "/" + importID,
			Header:  forwardAgentHeaders(r.Header, agentWriteHeaders),
			Timeout: agentBackupImportCancelTimeout,
		})
		if err != nil {
			o.writeInventoryFailure(w, err)
			return
		}
		o.writeAgentReadResponse(w, r, id, resp)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only GET, HEAD and DELETE are supported here")
		return
	}
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method: r.Method, NodeID: id,
		Path:    agentDockerBackupImports + "/" + importID,
		Header:  forwardAgentHeaders(r.Header, agentReadHeaders),
		Timeout: agentBackupImportInitTimeout,
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

func (o Options) proxyBackupImportChunk(w http.ResponseWriter, r *http.Request,
	importID, index string) {
	if r.Method != http.MethodPut {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "only PUT sends a chunk")
		return
	}
	if !validBackupImportIndex(index) {
		writeError(w, http.StatusNotFound, "upload_not_found", "no such import session")
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	extendPanelUploadDeadline(w, agentBackupImportChunkTimeout, 0)
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method: http.MethodPut, NodeID: id,
		Path:    agentDockerBackupImports + "/" + importID + "/chunks/" + index,
		Header:  forwardAgentHeaders(r.Header, agentUploadChunkHeaders),
		Body:    r.Body,
		Timeout: agentBackupImportChunkTimeout,
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

func (o Options) proxyBackupImportComplete(w http.ResponseWriter, r *http.Request, importID string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "only POST completes an import")
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	body, ok := readBoundedBody(w, r, agentBackupImportJSONMax, "the complete metadata exceeds 64 KiB")
	if !ok {
		return
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method: http.MethodPost, NodeID: id,
		Path:      agentDockerBackupImports + "/" + importID + "/complete",
		Header:    forwardAgentHeaders(r.Header, agentUploadHeaders),
		BodyBytes: body, Timeout: agentBackupImportCompleteTimeout,
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

func (o Options) proxyBackupImportRestore(w http.ResponseWriter, r *http.Request, importID string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "only POST restores an import")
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
		Method: http.MethodPost, NodeID: id,
		Path:      agentDockerBackupImports + "/" + importID + "/restore",
		Header:    forwardAgentHeaders(r.Header, agentWriteHeaders),
		BodyBytes: body, Timeout: agentBackupImportRestoreTimeout,
		Approval: &bff.ApprovalRequest{
			NodeID: id, Tool: "docker.backup.restore",
			Risk: bff.ApprovalRiskWrite, Actor: agentWriteActor(r),
		},
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}
