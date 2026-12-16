package agentcore

// P4a-8: the image export byte pair. POST /v1/images/save writes one tar under
// the node's export directory and answers the name the panel downloads;
// GET /v1/images/exports/{name}/download streams that file back. Both routes
// stay on the agent's own state tree: the panel never sees the absolute path,
// and the download is a read (no approval token).
//
// The save action is docker.image (write), the same id tagging uses: it adds a
// local file, not a destructive image mutation. Its answer is deliberately not
// protocol.DockerImageSaveResult's Path field: that field is the agent's local
// filesystem layout and must not cross the API boundary. The name is the only
// handle the panel needs.
//
// The download is served through imageManager.ExportPath, which accepts only a
// regular file directly inside the export directory. The manager is reached
// through the optional dockerImageExporter interface so every existing
// dockerManager fake keeps compiling; production *agentDocker implements it.

import (
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

const (
	// apiPathImagesSave is the one export-creation route. It sits beside
	// /v1/images/pull and /v1/images/tag and is claimed before the image item
	// catch-all.
	apiPathImagesSave = apiPathImages + "/save"
	// apiPathImagesExports is the export directory namespace. A download is the
	// only address below it, so every other shape is a 404 on a claimed path.
	apiPathImagesExports = apiPathImages + "/exports"
	// dockerImageExportAction is the leaf of the download route.
	dockerImageExportAction = "download"
	// dockerImageExportContentType is the artifact's media type. A docker save
	// tar has no registered type of its own; this one keeps a browser from
	// rendering the bytes inline.
	dockerImageExportContentType = "application/x-tar"
)

// dockerImageExporter is the optional export-directory half of the Docker
// backend. It is separate from dockerManager (Do) so the many route fakes that
// only answer Do stay valid; a backend without it answers 503 on download.
type dockerImageExporter interface {
	ExportPath(string) (string, error)
}

// ExportPath resolves one export name for the download route. Production
// *agentDocker delegates to the image manager, which owns the export directory
// and the regular-file check.
func (a *agentDocker) ExportPath(name string) (string, error) {
	if a == nil || a.images == nil {
		return "", dockerctl.Coded(protocol.CodeDockerUnavailable,
			"Docker 导出目录未初始化")
	}
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\") {
		return "", dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"导出文件名无效")
	}
	// imageManager.stateFile expects a path, not a bare name, and re-checks
	// that it is a regular file directly under the export directory. The
	// Lstat here separates "gone" (404) from "not a regular file" (409): the
	// manager reports both as one docker_error. A symlinked export directory
	// is not a directory this route may read through.
	dirInfo, err := os.Lstat(a.images.exports)
	if err != nil {
		if os.IsNotExist(err) {
			return "", dockerctl.Coded(protocol.CodeDockerImageNotFound,
				"导出文件不存在或已过期")
		}
		return "", dockerctl.Coded(protocol.CodeDockerError, "导出目录不可读")
	}
	if !dirInfo.IsDir() {
		return "", dockerctl.Coded(protocol.CodeDockerImageInvalid,
			"导出目录不是普通目录")
	}
	path := filepath.Join(a.images.exports, name)
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", dockerctl.Coded(protocol.CodeDockerImageNotFound,
				"导出文件不存在或已过期")
		}
		return "", dockerctl.Coded(protocol.CodeDockerError, "导出文件不可读")
	}
	if !info.Mode().IsRegular() {
		return "", dockerctl.Coded(protocol.CodeDockerImageInvalid,
			"导出文件不是普通文件")
	}
	return a.images.ExportPath(path)
}

// routeImageSave owns POST /v1/images/save. The backend gate and the approval
// gate both run before the handler, exactly like the pull/tag routes.
func (s *APIServer) routeImageSave(w http.ResponseWriter, r *http.Request, rid string) {
	s.routeImageWrite(w, r, rid, apiToolDockerImage, s.handleDockerImageSave)
}

// handleDockerImageSave answers POST /v1/images/save with a JSON body
// {"reference":"..."}. The response reports the download name and byte count,
// never the local path the manager wrote. `docker save` is size-proportional
// and its budget is minutes, so the response's write deadline is raised to the
// action's own budget before the daemon call: the server's 30s default would
// drop the answer of a multi-GB save and leave the tar behind unreported.
func (s *APIServer) handleDockerImageSave(w http.ResponseWriter, r *http.Request, rid string) {
	mgr, ok := s.dockerBackend(w, rid)
	if !ok {
		return
	}
	var body struct {
		Reference string `json:"reference,omitempty"`
	}
	if !decodeDockerJSON(w, r, rid, &body) {
		return
	}
	req := protocol.DockerManageRequest{
		Action: protocol.DockerActionImageSave, Reference: body.Reference,
	}
	if err := dockerctl.NormalizeManageRequest(&req); err != nil {
		writeDockerError(w, rid, err)
		return
	}
	extendDockerWriteDeadline(w, req.Action)
	ctx, cancel := dockerActionContext(r.Context(), req.Action)
	defer cancel()
	data, err := mgr.Do(ctx, req)
	if err != nil {
		writeDockerError(w, rid, err)
		return
	}
	save, ok := dockerImageSaveResult(data)
	if !ok {
		writeDockerError(w, rid, dockerctl.Coded(protocol.CodeDockerError,
			"镜像导出结果无效"))
		return
	}
	if save.Reference == "" {
		save.Reference = req.Reference
	}
	s.emitActionAudit(r, "docker.image.save", apiToolDockerImage, save.Reference, nil)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, RequestID: rid,
		Data: dockerImageSaveAnswer{
			Reference: save.Reference, Name: save.Name, Bytes: save.Bytes,
		},
	})
}

// dockerImageSaveAnswer is the save response without the local Path. It has
// the same three public fields the agent API promises; the panel only needs
// the name to build the download URL.
type dockerImageSaveAnswer struct {
	Reference string `json:"reference"`
	Name      string `json:"name"`
	Bytes     int64  `json:"bytes"`
}

// dockerImageSaveResult accepts the value or pointer the manager may return.
func dockerImageSaveResult(data any) (protocol.DockerImageSaveResult, bool) {
	switch out := data.(type) {
	case protocol.DockerImageSaveResult:
		return out, true
	case *protocol.DockerImageSaveResult:
		if out != nil {
			return *out, true
		}
	}
	return protocol.DockerImageSaveResult{}, false
}

// routeImageExports owns /v1/images/exports[/...]. The route is exact by
// construction: a name that is not one segment, a missing download leaf or a
// dot segment names no export and answers 404, never a filesystem path.
func (s *APIServer) routeImageExports(w http.ResponseWriter, r *http.Request, rid string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeMethodNotAllowed(w, rid, "GET, HEAD")
		return
	}
	name, ok := dockerImageExportName(r)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
		return
	}
	s.handleDockerImageExportDownload(w, r, rid, name)
}

// handleDockerImageExportDownload streams one previously exported tar. The
// manager resolves the name against its export directory; this handler only
// proves the path it got back is a regular file and serves it. ServeContent
// owns HEAD, Range and the conditional headers, so the bytes never land in
// memory.
func (s *APIServer) handleDockerImageExportDownload(w http.ResponseWriter, r *http.Request,
	rid, name string) {
	file, info, ok := s.openDockerImageExport(w, rid, name)
	if !ok {
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", dockerImageExportContentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment",
		map[string]string{"filename": info.Name()}))
	extendDownloadDeadline(w)
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
}

// openDockerImageExport asks the backend for the path and re-checks the leaf:
// it must be the name that was requested, a regular file, and the opened handle
// must still be one. The export-directory rule itself belongs to
// imageManager.ExportPath, which owns the directory.
func (s *APIServer) openDockerImageExport(w http.ResponseWriter, rid, name string) (*os.File, fs.FileInfo, bool) {
	mgr, ok := s.dockerBackend(w, rid)
	if !ok {
		return nil, nil, false
	}
	exporter, ok := mgr.(dockerImageExporter)
	if !ok {
		writeAPIError(w, http.StatusServiceUnavailable, protocol.CodeDockerUnavailable,
			"Docker 导出目录未初始化", rid)
		return nil, nil, false
	}
	path, err := exporter.ExportPath(name)
	if err != nil {
		writeDockerImageExportError(w, rid, err)
		return nil, nil, false
	}
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			writeDockerImageExportMissing(w, rid)
			return nil, nil, false
		}
		writeDockerError(w, rid, dockerctl.Coded(protocol.CodeDockerError,
			"导出文件不可读"))
		return nil, nil, false
	}
	if !info.Mode().IsRegular() {
		writeDockerImageExportConflict(w, rid, "导出文件不是普通文件")
		return nil, nil, false
	}
	file, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			writeDockerImageExportMissing(w, rid)
			return nil, nil, false
		}
		writeDockerError(w, rid, dockerctl.Coded(protocol.CodeDockerError,
			"导出文件不可读"))
		return nil, nil, false
	}
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		writeDockerImageExportConflict(w, rid, "导出文件不是普通文件")
		return nil, nil, false
	}
	return file, info, true
}

// dockerImageExportName returns the decoded name after
// /v1/images/exports/ and before /download. The name is one path segment:
// "/", "\", a dot segment, control characters or a missing leaf name no
// artifact, and the agent discloses nothing about the export directory.
func dockerImageExportName(r *http.Request) (string, bool) {
	escaped := r.URL.EscapedPath()
	rest, ok := strings.CutPrefix(escaped, apiPathImagesExports+"/")
	if !ok {
		return "", false
	}
	segment, ok := strings.CutSuffix(rest, "/"+dockerImageExportAction)
	if !ok || segment == "" || strings.Contains(segment, "/") {
		return "", false
	}
	name, err := url.PathUnescape(segment)
	if err != nil {
		return "", false
	}
	if name == "" || name == "." || name == ".." ||
		strings.ContainsAny(name, "/\\") {
		return "", false
	}
	for _, c := range name {
		if unicode.IsControl(c) || c == '\uFFFD' {
			return "", false
		}
	}
	return name, true
}

// writeDockerImageExportError maps a backend path failure: a bad or unservable
// name is a 409 conflict, a missing artifact is 404, and an unavailable backend
// is 503. imageManager.stateFile reports a missing or unreadable export as a
// plain docker_error, which is gone from the caller's point of view; an uncoded
// failure keeps the surface's 502.
func writeDockerImageExportError(w http.ResponseWriter, rid string, err error) {
	switch dockerctl.CodeOf(err) {
	case protocol.CodeDockerRequestInvalid, protocol.CodeDockerImageInvalid:
		writeDockerImageExportConflict(w, rid, err.Error())
	case protocol.CodeDockerImageNotFound, protocol.CodeDockerError:
		writeDockerImageExportMissing(w, rid)
	case protocol.CodeDockerUnavailable:
		writeAPIError(w, http.StatusServiceUnavailable, protocol.CodeDockerUnavailable, err.Error(), rid)
	default:
		writeDockerError(w, rid, err)
	}
}

func writeDockerImageExportMissing(w http.ResponseWriter, rid string) {
	writeAPIError(w, http.StatusNotFound, protocol.CodeDockerImageNotFound,
		"导出文件不存在或已过期", rid)
}

func writeDockerImageExportConflict(w http.ResponseWriter, rid, msg string) {
	writeAPIError(w, http.StatusConflict, protocol.CodeDockerImageInvalid, msg, rid)
}
