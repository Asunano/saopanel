package agentcore

// P12-3 HTTP surface of the bundle import:
//
//   POST   /v1/docker/backups/imports                    init (approval docker.backup)
//   PUT    /v1/docker/backups/imports/{id}/chunks/{n}    raw chunk
//   POST   /v1/docker/backups/imports/{id}/complete      verify size/hash and validate
//   POST   /v1/docker/backups/imports/{id}/restore       synchronous restore (approval docker.backup.restore)
//   GET    /v1/docker/backups/imports/{id}               status
//   DELETE /v1/docker/backups/imports/{id}               cancel (stop-loss)
//
// The upload id is the only handle: no route accepts a filesystem path, and a
// decoded dot segment never becomes part of one.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

const (
	// apiPathDockerBackupImports is the collection under the P12 backup tree.
	apiPathDockerBackupImports = apiPathDockerBackups + "/imports"

	backupImportKindInit     = "init"
	backupImportKindSession  = "session"
	backupImportKindChunk    = "chunk"
	backupImportKindComplete = "complete"
	backupImportKindRestore  = "restore"

	// The two long calls answer after real work, so their write deadlines
	// outlive the context budget by the margin the error answer needs: a
	// complete or a restore that runs out of time must still be able to write
	// its 504 or its conflict body instead of dropping the connection.
	backupImportCompleteDeadline = uploadCompleteTimeout + writeDeadlineMargin
	backupImportRestoreDeadline  = dockerBackupTimeout + writeDeadlineMargin
)

func init() { writeToolMethod[apiToolDockerBackupRestore] = http.MethodPost }

type backupImportRoute struct {
	kind  string
	id    string
	index string
}

// routeDockerBackupImports claims the import subtree. It is consulted before
// the project routes so a malformed import shape is this surface's 404.
func (s *APIServer) routeDockerBackupImports(w http.ResponseWriter, r *http.Request, rid string) bool {
	route, ok := parseBackupImportRoute(r)
	if !ok {
		return false
	}
	switch route.kind {
	case backupImportKindInit:
		s.routeBackupImportInit(w, r, rid)
	case backupImportKindSession:
		s.handleBackupImportSession(w, r, rid, route.id)
	case backupImportKindChunk:
		s.handleBackupImportChunk(w, r, rid, route.id, route.index)
	case backupImportKindComplete:
		s.handleBackupImportComplete(w, r, rid, route.id)
	case backupImportKindRestore:
		s.handleBackupImportRestore(w, r, rid, route.id)
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	}
	return true
}

// parseBackupImportRoute decodes the escaped path after /imports exactly once.
func parseBackupImportRoute(r *http.Request) (backupImportRoute, bool) {
	escaped := r.URL.EscapedPath()
	rest, ok := strings.CutPrefix(escaped, apiPathDockerBackupImports)
	if !ok || (rest != "" && !strings.HasPrefix(rest, "/")) {
		return backupImportRoute{}, false
	}
	rest = strings.TrimPrefix(rest, "/")
	if rest == "" {
		return backupImportRoute{kind: backupImportKindInit}, true
	}
	parts := strings.Split(rest, "/")
	for i := range parts {
		decoded, err := url.PathUnescape(parts[i])
		if err != nil {
			return backupImportRoute{}, false
		}
		parts[i] = decoded
	}
	return backupImportShape(parts)
}

func backupImportShape(parts []string) (backupImportRoute, bool) {
	switch {
	case len(parts) == 1:
		return backupImportRoute{kind: backupImportKindSession, id: parts[0]}, true
	case len(parts) == 2 && parts[1] == "complete":
		return backupImportRoute{kind: backupImportKindComplete, id: parts[0]}, true
	case len(parts) == 2 && parts[1] == "restore":
		return backupImportRoute{kind: backupImportKindRestore, id: parts[0]}, true
	case len(parts) == 3 && parts[1] == "chunks":
		return backupImportRoute{kind: backupImportKindChunk, id: parts[0], index: parts[2]}, true
	default:
		return backupImportRoute{}, false
	}
}

// backupImportBackend resolves the optional import half of the Docker backend.
func (s *APIServer) backupImportBackend(w http.ResponseWriter,
	rid string) (dockerBackupImporter, bool) {
	mgr, ok := s.dockerBackend(w, rid)
	if !ok {
		return nil, false
	}
	importer, ok := mgr.(dockerBackupImporter)
	if !ok {
		writeAPIError(w, http.StatusServiceUnavailable, protocol.CodeDockerUnavailable,
			"Docker 导入后端未初始化", rid)
		return nil, false
	}
	return importer, true
}

func (s *APIServer) routeBackupImportInit(w http.ResponseWriter, r *http.Request, rid string) {
	if _, ok := s.backupImportBackend(w, rid); !ok {
		return
	}
	s.runWrite(w, r, apiToolDockerBackup, rid,
		func(w http.ResponseWriter, r *http.Request, rid string) {
			s.handleBackupImportInit(w, r, rid)
		})
}

func (s *APIServer) handleBackupImportInit(w http.ResponseWriter, r *http.Request, rid string) {
	backend, ok := s.backupImportBackend(w, rid)
	if !ok {
		return
	}
	var req agentapi.DockerBackupImportInitRequest
	if !decodeDockerJSON(w, r, rid, &req) {
		return
	}
	out, err := backend.BackupImportCreate(r.Context(), req)
	if err != nil {
		writeBackupImportCreateError(w, rid, err)
		return
	}
	w.Header().Set("Location", out.UploadURL)
	s.emitActionAudit(r, "docker.backup.import", apiToolDockerBackup, out.ImportID,
		map[string]any{"filename": out.Filename, "bytes": out.Size})
	writeAPIJSON(w, http.StatusCreated, agentapi.Envelope{OK: true, RequestID: rid, Data: out})
}

func (s *APIServer) handleBackupImportSession(w http.ResponseWriter, r *http.Request,
	rid, id string) {
	backend, ok := s.backupImportBackend(w, rid)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		status, err := backend.BackupImportStatus(r.Context(), id)
		if err != nil {
			writeBackupImportError(w, rid, err)
			return
		}
		writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, RequestID: rid, Data: status})
	case http.MethodDelete:
		out, err := backend.BackupImportCancel(r.Context(), id)
		if err != nil {
			writeBackupImportError(w, rid, err)
			return
		}
		s.emitActionAudit(r, "docker.backup.import.cancel", apiToolDockerBackup, id, nil)
		writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, RequestID: rid, Data: out})
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, DELETE")
	}
}

func (s *APIServer) handleBackupImportChunk(w http.ResponseWriter, r *http.Request,
	rid, id, rawIndex string) {
	if r.Method != http.MethodPut {
		writeMethodNotAllowed(w, rid, http.MethodPut)
		return
	}
	backend, ok := s.backupImportBackend(w, rid)
	if !ok {
		return
	}
	index, ok := parseUploadIndex(rawIndex)
	if !ok {
		writeAPIFieldError(w, rid, "index", "index must be a non-negative integer")
		return
	}
	extendUploadDeadlines(w, uploadChunkReadTimeout, uploadChunkReadTimeout)
	out, err := backend.BackupImportChunk(r.Context(), id, index, r.Body)
	if err != nil {
		writeBackupImportError(w, rid, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, RequestID: rid, Data: out})
}

func (s *APIServer) handleBackupImportComplete(w http.ResponseWriter, r *http.Request,
	rid, id string) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, rid, http.MethodPost)
		return
	}
	backend, ok := s.backupImportBackend(w, rid)
	if !ok {
		return
	}
	var req protocol.DockerBackupImportCompleteRequest
	if !decodeDockerJSON(w, r, rid, &req) {
		return
	}
	extendUploadDeadlines(w, 0, backupImportCompleteDeadline)
	ctx, cancel := context.WithTimeout(r.Context(), uploadCompleteTimeout)
	defer cancel()
	status, err := backend.BackupImportComplete(ctx, id, req.Password)
	if err != nil {
		writeBackupImportError(w, rid, err)
		return
	}
	extra := map[string]any{"bytes": status.Size}
	if status.Manifest != nil {
		extra["project"] = status.Manifest.Project
	}
	s.emitActionAudit(r, "docker.backup.import.verify", apiToolDockerBackup, id, extra)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, RequestID: rid, Data: status})
}

func (s *APIServer) handleBackupImportRestore(w http.ResponseWriter, r *http.Request,
	rid, id string) {
	if _, ok := s.backupImportBackend(w, rid); !ok {
		return
	}
	s.runWrite(w, r, apiToolDockerBackupRestore, rid,
		func(w http.ResponseWriter, r *http.Request, rid string) {
			s.runBackupImportRestore(w, r, rid, id)
		})
}

func (s *APIServer) runBackupImportRestore(w http.ResponseWriter, r *http.Request,
	rid, id string) {
	backend, ok := s.backupImportBackend(w, rid)
	if !ok {
		return
	}
	var req protocol.DockerBackupRestoreRequest
	if !decodeDockerJSON(w, r, rid, &req) {
		return
	}
	// A restore can load several images and unpack volumes: it is one bounded
	// synchronous call, like the export. The write deadline outlives the
	// context budget, so a timed-out or refused restore still answers.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(backupImportRestoreDeadline))
	ctx, cancel := context.WithTimeout(r.Context(), dockerBackupTimeout)
	defer cancel()
	result, err := backend.BackupImportRestore(ctx, id, req)
	if err != nil {
		writeBackupRestoreError(w, rid, result, err)
		return
	}
	s.emitActionAudit(r, "docker.backup.restore", apiToolDockerBackupRestore, id,
		map[string]any{"project": result.Project, "started": result.Started,
			"images": len(result.Images), "volumes": len(result.Volumes)})
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, RequestID: rid, Data: result})
}

func writeBackupImportCreateError(w http.ResponseWriter, rid string, err error) {
	switch {
	case errors.Is(err, errBackupImportName):
		writeAPIFieldError(w, rid, "filename", err.Error())
	case errors.Is(err, errBackupImportEmpty):
		writeAPIFieldError(w, rid, "size", "size must be positive")
	default:
		writeBackupImportError(w, rid, err)
	}
}

func writeBackupImportError(w http.ResponseWriter, rid string, err error) {
	switch {
	case errors.Is(err, errBackupImportNotFound):
		writeAPIError(w, http.StatusNotFound, protocol.CodeDockerBackupNotFound,
			"导入任务不存在或已过期", rid)
	case errors.Is(err, errBackupImportIndex):
		writeAPIFieldError(w, rid, "index", "index is outside this session")
	case errors.Is(err, errBackupImportOrder):
		writeAPIError(w, http.StatusConflict, protocol.CodeDockerConflict,
			"分片必须按顺序上传", rid)
	case errors.Is(err, errBackupImportShort):
		writeAPIError(w, http.StatusConflict, protocol.CodeDockerConflict,
			"暂存字节数与声明大小不符", rid)
	case errors.Is(err, errBackupImportHash):
		writeAPIError(w, http.StatusUnprocessableEntity, protocol.CodeDockerBackupInvalid,
			"暂存文件的 SHA256 与声明不符", rid)
	case errors.Is(err, errBackupImportBusy), errors.Is(err, errBackupImportClosed):
		writeAPIError(w, http.StatusConflict, protocol.CodeDockerConflict, err.Error(), rid)
	case err != nil && strings.Contains(err.Error(), "chunk length does not match"):
		writeAPIError(w, http.StatusUnprocessableEntity, protocol.CodeDockerConflict,
			"分片长度与该序号不符", rid)
	default:
		writeDockerError(w, rid, err)
	}
}

// writeBackupRestoreError keeps the structured conflicts on the 409 body: the
// page shows exactly what blocked the restore instead of parsing a message.
func writeBackupRestoreError(w http.ResponseWriter, rid string,
	result protocol.DockerBackupRestoreResult, err error) {
	code := dockerctl.CodeOf(err)
	if code == protocol.CodeDockerBackupConflict || len(result.Conflicts) > 0 {
		writeAPIErrorDetails(w, http.StatusConflict, protocol.CodeDockerBackupConflict,
			err.Error(), rid, map[string]any{"conflicts": result.Conflicts})
		return
	}
	writeBackupImportError(w, rid, err)
}
