package agentcore

// P12 standalone-container backup routes. They sit inside the same
// /v1/docker/backups surface as the project bundle routes, use the same
// docker.backup approval and the same download media types, and never accept a
// filesystem path: the container name and archive name are validated here, then
// resolved under the agent's containers backup tree.
//
// The export is a synchronous write like the project export: it can outlive the
// server's default write deadline, so the handler extends that deadline and
// bounds the work with its own context.

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

const apiPathDockerBackupContainers = apiPathDockerBackups + "/containers"

// dockerContainerBackup is the optional container-backup half of the backend.
type dockerContainerBackup interface {
	ExportContainerBackup(ctx context.Context, container string,
		req protocol.DockerBackupExportRequest) (protocol.DockerBackupContainerExportResult, error)
	ContainerBackupArchivePath(container, name string) (string, error)
}

type dockerContainerBackupRoute struct {
	kind      string
	container string
	name      string
}

// parseDockerContainerBackupRoute accepts exactly:
//
//	containers/{container}/export
//	containers/{container}/archives/{name}/download
func parseDockerContainerBackupRoute(r *http.Request) (dockerContainerBackupRoute, bool) {
	rest, ok := strings.CutPrefix(r.URL.EscapedPath(), apiPathDockerBackupContainers+"/")
	if !ok {
		return dockerContainerBackupRoute{}, false
	}
	raw := strings.Split(rest, "/")
	for i := range raw {
		decoded, err := url.PathUnescape(raw[i])
		if err != nil {
			return dockerContainerBackupRoute{}, false
		}
		raw[i] = decoded
	}
	if len(raw) == 2 && raw[0] != "" && raw[1] == dockerBackupExportAction {
		ref, err := dockerctl.NormalizeContainerRef(raw[0])
		if err != nil {
			return dockerContainerBackupRoute{}, false
		}
		return dockerContainerBackupRoute{kind: dockerBackupExportAction, container: ref}, true
	}
	if len(raw) == 4 && raw[0] != "" && raw[1] == "archives" &&
		raw[2] != "" && raw[3] == dockerBackupDownloadAction {
		ref, err := dockerctl.NormalizeContainerRef(raw[0])
		if err != nil {
			return dockerContainerBackupRoute{}, false
		}
		return dockerContainerBackupRoute{kind: dockerBackupDownloadAction,
			container: ref, name: raw[2]}, true
	}
	return dockerContainerBackupRoute{}, false
}

func (s *APIServer) containerBackupBackend(w http.ResponseWriter,
	rid string) (dockerContainerBackup, bool) {
	mgr, ok := s.dockerBackend(w, rid)
	if !ok {
		return nil, false
	}
	backend, ok := mgr.(dockerContainerBackup)
	if !ok {
		writeAPIError(w, http.StatusServiceUnavailable, protocol.CodeDockerUnavailable,
			"Docker 容器备份后端未初始化", rid)
		return nil, false
	}
	return backend, true
}

func (s *APIServer) routeDockerContainerBackupExport(w http.ResponseWriter,
	r *http.Request, rid, container string) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, rid, http.MethodPost)
		return
	}
	if _, ok := s.containerBackupBackend(w, rid); !ok {
		return
	}
	s.runWrite(w, r, apiToolDockerBackup, rid,
		func(w http.ResponseWriter, r *http.Request, rid string) {
			s.handleDockerContainerBackupExport(w, r, rid, container)
		})
}

func (s *APIServer) handleDockerContainerBackupExport(w http.ResponseWriter,
	r *http.Request, rid, container string) {
	backend, ok := s.containerBackupBackend(w, rid)
	if !ok {
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(dockerBackupResponseDeadline))
	ctx, cancel := context.WithTimeout(r.Context(), dockerBackupTimeout)
	defer cancel()
	req, ok := readDockerBackupExportRequest(w, r, rid)
	if !ok {
		return
	}
	out, err := backend.ExportContainerBackup(ctx, container, req)
	if err != nil {
		writeDockerError(w, rid, err)
		return
	}
	s.emitActionAudit(r, "docker.backup.container.export", apiToolDockerBackup,
		out.Container, map[string]any{"name": out.Name, "bytes": out.Bytes,
			"encrypted": out.Encrypted, "consistent": out.Manifest.Consistent})
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, RequestID: rid, Data: out})
}

func (s *APIServer) handleDockerContainerBackupDownload(w http.ResponseWriter,
	r *http.Request, rid, container, name string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeMethodNotAllowed(w, rid, "GET, HEAD")
		return
	}
	if !validDockerBackupName(name) {
		writeAPIError(w, http.StatusNotFound, protocol.CodeDockerBackupNotFound,
			"备份文件不存在或已过期", rid)
		return
	}
	backend, ok := s.containerBackupBackend(w, rid)
	if !ok {
		return
	}
	s.serveDockerBackupArchive(w, r, rid, name, func() (string, error) {
		return backend.ContainerBackupArchivePath(container, name)
	})
}
