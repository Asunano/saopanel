package agentcore

// P2b-3: agent file writes; reads stay in api_files.go.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"saopanel/internal/core/safety/pipeline"
	"saopanel/internal/core/safety/snapshot"
	"saopanel/internal/core/trash"
	"saopanel/internal/paths"
	"saopanel/pkg/agentapi"
)

const (
	apiPathFilesDirectories  = "/v1/files/directories"
	apiPathFilesRename       = "/v1/files/rename"
	apiPathFilesCopy         = "/v1/files/copy"
	apiPathFilesChmod        = "/v1/files/chmod"
	apiPathFilesTrash        = "/v1/files/trash"
	apiPathFilesTrashRestore = "/v1/files/trash/restore"
	apiPathFilesTrashPurge   = "/v1/files/trash/purge"

	// maxFileWriteBytes is the §2.6 small-write bound. Larger payloads must
	// use the two-phase upload, which is not part of P2b-3.
	maxFileWriteBytes = 4 << 20
	// fileJSONBodyMaxBytes bounds the small JSON bodies (mkdir/rename/copy/
	// chmod/trash). They carry paths and a mode, never content.
	fileJSONBodyMaxBytes = 64 << 10

	// apiLocalAdminActor is the audit actor of every write in P2. The static
	// token maps to client_id=local, sub=static (§3.4); a token identity does
	// not exist yet, so the break-glass name is the honest one.
	apiLocalAdminActor = "local-admin"
)

// wireFileWrites builds the snapshot store, the pipeline and the trash store.
// A failure is not a startup failure: reads keep working and the write
// endpoints answer 503 file_not_wired instead of pretending to be safe.
func (s *APIServer) wireFileWrites(root string) {
	s.tr = trash.New(trash.Options{Root: filepath.Join(root, "state", "trash")})
	snaps := snapshot.New(paths.Under(root).Snapshots(), snapshot.Options{})
	pipe, err := pipeline.New(pipeline.Options{Policy: s.pol, Snapshots: snaps, Logger: s.log})
	if err != nil {
		s.log.Error("agent api: file write pipeline is not wired", "err", err)
		return
	}
	s.pipe = pipe
}

// routeFilesLogs dispatches the whole file and log surface. It reports false
// for an unknown path so route answers the same JSON 404 as before. It lives
// next to the write routes (not in api_server.go) to keep that file inside the
// architecture budget.
func (s *APIServer) routeFilesLogs(w http.ResponseWriter, r *http.Request, rid string) bool {
	if s.routeUploads(w, r, rid) {
		return true
	}
	if s.routeLogsLifecycle(w, r, rid) {
		return true
	}
	switch r.URL.Path {
	case apiPathFiles:
		s.routeFilesCollection(w, r, rid)
	case apiPathFilesContent:
		s.routeFileContent(w, r, rid)
	case apiPathFilesRoots:
		if requireGET(w, r, rid) {
			s.handleFileRoots(w, r, rid)
		}
	case apiPathFilesStat:
		if requireGET(w, r, rid) {
			s.handleFileStat(w, r, rid)
		}
	case apiPathFilesSearch:
		if requireGET(w, r, rid) {
			s.handleFileSearch(w, r, rid)
		}
	case apiPathFilesProperties:
		if requireGET(w, r, rid) {
			s.handleFileProperties(w, r, rid)
		}
	case apiPathLogsSources:
		if requireGET(w, r, rid) {
			s.handleLogSources(w, r, rid)
		}
	case apiPathLogsTail:
		if requireGET(w, r, rid) {
			s.handleLogTail(w, r, rid)
		}
	case apiPathLogsQuery:
		if requireGET(w, r, rid) {
			s.handleLogQuery(w, r, rid)
		}
	case apiPathLogsTailStream:
		if requireGET(w, r, rid) {
			s.handleLogTailStream(w, r, rid)
		}
	default:
		return s.routeLogAudit(w, r, rid) || s.routeLogAnalytics(w, r, rid) || s.routeFileWrite(w, r, rid)
	}
	return true
}

// routeFilesCollection splits GET/DELETE on /v1/files.
func (s *APIServer) routeFilesCollection(w http.ResponseWriter, r *http.Request, rid string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleFileList(w, r, rid)
	case http.MethodDelete:
		s.runWrite(w, r, apiToolFilesDelete, rid, s.handleFileDelete)
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, DELETE")
	}
}

// routeFileContent splits the read and write meanings of the same path.
func (s *APIServer) routeFileContent(w http.ResponseWriter, r *http.Request, rid string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleFileContent(w, r, rid)
	case http.MethodPut:
		s.runWrite(w, r, apiToolFilesWrite, rid, s.handleFileWrite)
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, PUT")
	}
}

// apiWriteHandler is the shape every file-write handler has.
type apiWriteHandler func(http.ResponseWriter, *http.Request, string)

// routeFileWrite dispatches the P2b-3 write endpoints. It returns false for an
// unknown path, which is what turns into the 404. Each POST names its tool and
// enters runWrite, the shared method -> idempotency -> approval -> handler
// pipeline; the trash list is a read and stays open.
func (s *APIServer) routeFileWrite(w http.ResponseWriter, r *http.Request, rid string) bool {
	switch r.URL.Path {
	case apiPathFilesDirectories:
		s.runWrite(w, r, apiToolFilesMkdir, rid, s.handleFileMkdir)
	case apiPathFilesRename:
		s.runWrite(w, r, apiToolFilesRename, rid, s.handleFileRename)
	case apiPathFilesCopy:
		s.runWrite(w, r, apiToolFilesCopy, rid, s.handleFileCopy)
	case apiPathFilesMove:
		s.runWrite(w, r, apiToolFilesMove, rid, s.handleFileMove)
	case apiPathFilesTouch:
		s.runWrite(w, r, apiToolFilesTouch, rid, s.handleFileTouch)
	case apiPathFilesDeleteBatch:
		s.runWrite(w, r, apiToolFilesDeleteBatch, rid, s.handleFileDeleteBatch)
	case apiPathFilesChmod:
		s.runWrite(w, r, apiToolFilesChmod, rid, s.handleFileChmod)
	case apiPathFilesChown:
		s.runWrite(w, r, apiToolFilesChown, rid, s.handleFileChown)
	case apiPathFilesUpload:
		s.runWrite(w, r, apiToolFilesUpload, rid, s.handleFileUpload)
	case apiPathFilesCompress:
		s.runWrite(w, r, apiToolFilesCompress, rid, s.handleFileCompress)
	case apiPathFilesExtract:
		s.runWrite(w, r, apiToolFilesExtract, rid, s.handleFileExtract)
	case apiPathFilesTrash:
		if requireGET(w, r, rid) {
			s.handleFileTrashList(w, rid)
		}
	case apiPathFilesTrashRestore:
		s.runWrite(w, r, apiToolFilesTrashRestore, rid, s.handleFileTrashRestore)
	case apiPathFilesTrashPurge:
		s.runWrite(w, r, apiToolFilesTrashPurge, rid, s.handleFileTrashPurge)
	default:
		return false
	}
	return true
}

// runWrite is the single write pipeline: method, idempotency, approval,
// handler, idempotency finish. Without an Idempotency-Key it is exactly the old
// approval-then-handler path.
func (s *APIServer) runWrite(w http.ResponseWriter, r *http.Request, tool, rid string,
	handler apiWriteHandler) {
	if !requireWriteMethod(w, r, writeToolMethod[tool], rid) {
		return
	}
	pending, ok := s.beginIdempotent(w, r, rid)
	if !ok {
		return
	}
	if !s.requireApproval(w, r, tool, rid) {
		s.abortIdempotent(context.Background(), pending)
		return
	}
	if pending == nil {
		handler(w, r, rid)
		return
	}
	done := false
	defer func() {
		if !done {
			// The handler panicked or returned early. Drop the placeholder so
			// the client may retry instead of waiting for the 24h TTL.
			s.abortIdempotent(context.Background(), pending)
		}
	}()
	// The capture keeps the real writer reachable (Unwrap), so a handler that
	// raises its write deadline still reaches the connection.
	cap := newIdemCapture(w)
	handler(cap, r, rid)
	s.finishIdempotent(w, cap, pending, rid)
	done = true
}

func writeMethodNotAllowed(w http.ResponseWriter, rid, allow string) {
	w.Header().Set("Allow", allow)
	writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed",
		"method is not supported here", rid)
}

// fileWriteWired is the fail-closed gate for mutations. A server without a data
// root has no policy, pipeline or trash, so it must not look writable.
func (s *APIServer) fileWriteWired(w http.ResponseWriter, rid string) bool {
	if s.pol != nil && s.pipe != nil && s.tr != nil {
		return true
	}
	writeAPIError(w, http.StatusServiceUnavailable, "file_not_wired",
		"file write API is not wired to a data root", rid)
	return false
}

// fileTrashWired is the gate for the trash list, which needs the store but not
// the user-file pipeline.
func (s *APIServer) fileTrashWired(w http.ResponseWriter, rid string) bool {
	if s.tr != nil {
		return true
	}
	writeAPIError(w, http.StatusServiceUnavailable, "file_not_wired",
		"file trash is not wired to a data root", rid)
	return false
}

// handleFileWrite answers PUT /v1/files/content. The body is the new content,
// capped at 4 MiB; the precondition decides create vs overwrite.
func (s *APIServer) handleFileWrite(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.fileWriteWired(w, rid) {
		return
	}
	path, ok := apiFilePath(w, r, rid)
	if !ok {
		return
	}
	real, ok := s.prepareFileWrite(w, r, path, rid)
	if !ok {
		return
	}
	data, ok := readFileWriteBody(w, r, rid)
	if !ok {
		return
	}
	res, err := s.pipe.Run(r.Context(), pipeline.Request{
		Tool: "files.write", Actor: apiLocalAdminActor,
		Ops: []pipeline.Op{inheritOwner(pipeline.Op{Kind: pipeline.OpWrite, Path: real, Data: data}, real)},
	})
	if err != nil {
		writeFileOpError(w, err, rid)
		return
	}
	etag := fileETag(res.SHA256)
	w.Header().Set("ETag", etag)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: agentapi.FileWriteResult{
			Path: real, SHA256: res.SHA256, Bytes: res.Bytes,
			ETag: etag, SnapshotID: res.SnapshotID,
		},
		RequestID: rid,
	})
}

// prepareFileWrite applies the policy and the If-Match/If-None-Match rules and
// returns the normalized target. The body is still unread here: a precondition
// failure must not upload 4 MiB first.
func readFileWriteBody(w http.ResponseWriter, r *http.Request, rid string) ([]byte, bool) {
	if r.ContentLength > maxFileWriteBytes {
		writeFileWriteTooLarge(w, rid)
		return nil, false
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxFileWriteBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeFileWriteTooLarge(w, rid)
		} else {
			writeAPIError(w, http.StatusInternalServerError, "internal",
				"cannot read request body", rid)
		}
		return nil, false
	}
	return data, true
}

// isFileContentWrite marks the requests whose body may exceed the 1 MiB
// general bound: the PUT write, the POST upload and a chunk PUT. Each handler
// still enforces its own exact bound; this only decides which requests reach
// the route instead of being answered with a 413 before authentication.
func isFileContentWrite(r *http.Request) bool {
	if r.Method == http.MethodPut && r.URL.Path == apiPathFilesContent {
		return true
	}
	if r.Method == http.MethodPost && r.URL.Path == apiPathFilesUpload {
		return true
	}
	return r.Method == http.MethodPut && isUploadChunkPath(r.URL.Path)
}

// isUploadChunkPath reports the `<collection>/{id}/chunks/{index}` shape of
// either chunked surface. It is deliberately shallow: the handler validates the
// id and index; this helper only keeps the pre-auth body gate from refusing a
// chunk.
func isUploadChunkPath(path string) bool {
	for _, collection := range []string{apiPathFilesUploads, apiPathImagesUploads} {
		rest, ok := strings.CutPrefix(path, collection+"/")
		if !ok {
			continue
		}
		parts := strings.Split(rest, "/")
		if len(parts) == 3 && parts[1] == "chunks" {
			return true
		}
	}
	return false
}
