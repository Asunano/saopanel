package agentcore

// P12-1: project backup bundle export and download. The export is a synchronous
// write: it creates a tar.gz (or an encrypted .tar.gz.enc) under the agent's own
// docker/backups/projects tree and answers its name and manifest. An optional
// password wraps the finished archive; the password is never stored, logged or
// echoed. It is deliberately not a docker.manage action, because the result is
// a file and the HTTP surface owns the stream.
//
// Approval: docker.backup (write). The export reads the project and images, but
// it writes a new archive, so treating it as a read would let a read-only
// client create host files. The download is a read and carries no token.
//
// A full export of several multi-GB images does not fit the HTTP server's 30s
// write deadline, so the handler extends that deadline to dockerBackupTimeout
// and the context bounds the work; a job-based 202 flow is left for P12-3.

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"saopanel/internal/dockerbackup"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

const (
	apiPathDockerBackups        = "/v1/docker/backups"
	apiPathDockerBackupProjects = apiPathDockerBackups + "/projects"

	dockerBackupDownloadAction = "download"
	dockerBackupExportAction   = "export"
	dockerBackupContentType    = "application/gzip"
	// dockerBackupEncryptedContentType is a sealed bundle: no browser or proxy
	// should treat the bytes as gzip, because they are not.
	dockerBackupEncryptedContentType = "application/octet-stream"

	// dockerBackupBodyMaxBytes bounds the optional {password?, stop?} body.
	// The password itself is not length-limited by the format; this only keeps
	// a malformed request from becoming a memory read.
	dockerBackupBodyMaxBytes = 8 << 10

	// dockerBackupTimeout is the bounded synchronous export budget. It is much
	// larger than one image save (5m) because a project may carry several, but
	// finite so a stuck daemon cannot pin the handler forever.
	dockerBackupTimeout = 30 * time.Minute
	// dockerBackupResponseDeadline leaves room for the independent restart that
	// follows a stopped export; the HTTP write deadline must outlive it.
	dockerBackupResponseDeadline = dockerBackupTimeout + 10*time.Minute
	// dockerBackupDownloadTimeout bounds one whole download response, body
	// included. The server's 30s write deadline is absolute from the first
	// byte of the response rather than an idle gap, so a multi-GB bundle
	// streamed to a slow client is cut at 30s unless the handler raises it.
	// Four hours is the tunnel's own whole-stream budget, so a download that
	// outlives this one would be cut downstream anyway.
	dockerBackupDownloadTimeout = 4 * time.Hour
)

func init() { writeToolMethod[apiToolDockerBackup] = http.MethodPost }

// dockerProjectBackup is the optional half of the backend this surface needs.
// The many route fakes that only implement Do stay valid; a backend without it
// answers 503 on the pair.
type dockerProjectBackup interface {
	ExportProjectBackup(ctx context.Context, project string,
		req protocol.DockerBackupExportRequest) (protocol.DockerBackupExportResult, error)
	BackupArchivePath(project, name string) (string, error)
}

// routeDockerBackups owns every path under /v1/docker/backups. It is claimed
// before the generic /v1/docker 404 so a malformed shape is still a 404 from
// this surface.
func (s *APIServer) routeDockerBackups(w http.ResponseWriter, r *http.Request, rid string) {
	if s.routeDockerBackupImports(w, r, rid) {
		return
	}
	if route, ok := parseDockerContainerBackupRoute(r); ok {
		switch route.kind {
		case dockerBackupExportAction:
			s.routeDockerContainerBackupExport(w, r, rid, route.container)
		case dockerBackupDownloadAction:
			s.handleDockerContainerBackupDownload(w, r, rid, route.container, route.name)
		}
		return
	}
	route, ok := parseDockerBackupRoute(r)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
		return
	}
	switch route.kind {
	case dockerBackupExportAction:
		s.routeDockerBackupExport(w, r, rid, route.project)
	case dockerBackupDownloadAction:
		s.handleDockerBackupDownload(w, r, rid, route.project, route.name)
	}
}

type dockerBackupRoute struct {
	kind    string
	project string
	name    string
}

// parseDockerBackupRoute accepts exactly:
//
//	projects/{project}/export
//	projects/{project}/archives/{name}/download
//
// Every segment is decoded once from the escaped path; a decoded slash or dot
// segment is refused by the project/archive validators, so a traversal cannot
// become a route.
func parseDockerBackupRoute(r *http.Request) (dockerBackupRoute, bool) {
	escaped := r.URL.EscapedPath()
	rest, ok := strings.CutPrefix(escaped, apiPathDockerBackupProjects+"/")
	if !ok {
		return dockerBackupRoute{}, false
	}
	raw := strings.Split(rest, "/")
	for i := range raw {
		decoded, err := url.PathUnescape(raw[i])
		if err != nil {
			return dockerBackupRoute{}, false
		}
		raw[i] = decoded
	}
	if len(raw) == 2 && raw[0] != "" && raw[1] == dockerBackupExportAction {
		project, err := dockerctl.NormalizeProject(raw[0])
		if err != nil {
			return dockerBackupRoute{}, false
		}
		return dockerBackupRoute{kind: dockerBackupExportAction, project: project}, true
	}
	if len(raw) == 4 && raw[0] != "" && raw[1] == "archives" &&
		raw[2] != "" && raw[3] == dockerBackupDownloadAction {
		project, err := dockerctl.NormalizeProject(raw[0])
		if err != nil {
			return dockerBackupRoute{}, false
		}
		return dockerBackupRoute{kind: dockerBackupDownloadAction,
			project: project, name: raw[2]}, true
	}
	return dockerBackupRoute{}, false
}

// validDockerBackupName is the generator's grammar, shared with the filesystem
// resolver so the route cannot accept a name ArchivePath would reject (or miss
// an encrypted .tar.gz.enc the exporter now produces).
func validDockerBackupName(name string) bool {
	if name == "" || len(name) > 96 {
		return false
	}
	return dockerbackup.ValidArchiveName(name)
}

// dockerBackupContentTypeFor names the bytes without lying: an encrypted
// container is not gzip, so it is served as octet-stream.
func dockerBackupContentTypeFor(name string) string {
	if strings.HasSuffix(name, ".tar.gz.enc") {
		return dockerBackupEncryptedContentType
	}
	return dockerBackupContentType
}

// readDockerBackupExportRequest reads the optional JSON body. An absent or
// blank body is valid and means the defaults (plain archive, stop=true).
// Unknown fields are refused, so a typo cannot silently drop the password and
// publish a plaintext bundle.
func readDockerBackupExportRequest(w http.ResponseWriter, r *http.Request,
	rid string) (protocol.DockerBackupExportRequest, bool) {
	if r.Body == nil {
		return protocol.DockerBackupExportRequest{}, true
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, dockerBackupBodyMaxBytes+1))
	if err != nil {
		writeDockerError(w, rid, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"无法读取请求体"))
		return protocol.DockerBackupExportRequest{}, false
	}
	if len(raw) > dockerBackupBodyMaxBytes {
		writePayloadTooLarge(w, rid, "导出请求体超过 8 KiB")
		return protocol.DockerBackupExportRequest{}, false
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return protocol.DockerBackupExportRequest{}, true
	}
	var req protocol.DockerBackupExportRequest
	if err := decodeStrict(raw, &req); err != nil {
		writeDockerError(w, rid, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"导出请求体不是有效 JSON"))
		return protocol.DockerBackupExportRequest{}, false
	}
	return req, true
}

func (s *APIServer) backupBackend(w http.ResponseWriter, rid string) (dockerProjectBackup, bool) {
	mgr, ok := s.dockerBackend(w, rid)
	if !ok {
		return nil, false
	}
	backend, ok := mgr.(dockerProjectBackup)
	if !ok {
		writeAPIError(w, http.StatusServiceUnavailable, protocol.CodeDockerUnavailable,
			"Docker 项目备份后端未初始化", rid)
		return nil, false
	}
	return backend, true
}

func (s *APIServer) routeDockerBackupExport(w http.ResponseWriter, r *http.Request,
	rid, project string) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, rid, http.MethodPost)
		return
	}
	if _, ok := s.backupBackend(w, rid); !ok {
		return
	}
	s.runWrite(w, r, apiToolDockerBackup, rid,
		func(w http.ResponseWriter, r *http.Request, rid string) {
			s.handleDockerBackupExport(w, r, rid, project)
		})
}

func (s *APIServer) handleDockerBackupExport(w http.ResponseWriter, r *http.Request,
	rid, project string) {
	backend, ok := s.backupBackend(w, rid)
	if !ok {
		return
	}
	// A synchronous export can legitimately outlive the server's 30s write
	// deadline. Extend it for this response; the context below is the real
	// bound.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(dockerBackupResponseDeadline))
	ctx, cancel := context.WithTimeout(r.Context(), dockerBackupTimeout)
	defer cancel()
	req, ok := readDockerBackupExportRequest(w, r, rid)
	if !ok {
		return
	}
	out, err := backend.ExportProjectBackup(ctx, project, req)
	if err != nil {
		writeDockerError(w, rid, err)
		return
	}
	s.emitActionAudit(r, "docker.backup.export", apiToolDockerBackup, project,
		map[string]any{"name": out.Name, "bytes": out.Bytes,
			"encrypted": out.Encrypted, "consistent": out.Manifest.Consistent})
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, RequestID: rid, Data: out})
}

func (s *APIServer) handleDockerBackupDownload(w http.ResponseWriter, r *http.Request,
	rid, project, name string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeMethodNotAllowed(w, rid, "GET, HEAD")
		return
	}
	if !validDockerBackupName(name) {
		writeAPIError(w, http.StatusNotFound, protocol.CodeDockerBackupNotFound,
			"备份文件不存在或已过期", rid)
		return
	}
	backend, ok := s.backupBackend(w, rid)
	if !ok {
		return
	}
	s.serveDockerBackupArchive(w, r, rid, name, func() (string, error) {
		return backend.BackupArchivePath(project, name)
	})
}
