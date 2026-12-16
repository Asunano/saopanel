package api

// P12-1 project backup bundles on the panel side. The export mints
// docker.backup (write): the agent writes a new archive even though it only
// reads the project, so a read-class token would understate the effect. The
// download is a binary read and streams through the BFF untouched.
//
// Both shapes are mounted exactly (/api/v1/... and /api/nodes/{id}/v1/...)
// before the generic Docker read proxy, whose 4 MiB buffer and 5s budget would
// truncate a real archive. The project and archive name are one path segment
// each; the agent validates them again against its own backup directory.

import (
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
	"saopanel/internal/dockerctl"
)

const (
	// agentDockerBackupProjects is the agent's project bundle namespace.
	agentDockerBackupProjects = "/v1/docker/backups/projects"
	// agentDockerBackupContainers is the agent's standalone-container bundle
	// namespace. Both share the docker.backup approval and the download media
	// types; only the path segment differs.
	agentDockerBackupContainers = "/v1/docker/backups/containers"
	// agentDockerBackupTool is the approval id of the export.
	agentDockerBackupTool = "docker.backup"
	// agentDockerBackupExportTimeout covers the agent's 30-minute export budget
	// plus its independent 10-minute restart budget, and a margin. A stopped
	// project must be started again even if the export used its full budget.
	agentDockerBackupExportTimeout = 40*time.Minute + 30*time.Second
)

// mountAgentDockerBackupRoutes claims the whole backup namespace in both
// address shapes. The handler answers the method check itself, so a malformed
// shape never falls into the buffered Docker read.
func mountAgentDockerBackupRoutes(r chi.Router, o Options) {
	for _, prefix := range []string{
		"/nodes/{id}/v1/docker/backups", "/v1/docker/backups",
	} {
		r.HandleFunc(prefix+"/*", o.handleAgentDockerBackup)
	}
}

type agentDockerBackupRoute struct {
	export bool
	base   string
	owner  string
	name   string
}

// handleAgentDockerBackup dispatches the two exact shapes:
//
//	POST projects/{project}/export
//	GET  projects/{project}/archives/{name}/download
func (o Options) handleAgentDockerBackup(w http.ResponseWriter, r *http.Request) {
	if o.handleAgentDockerBackupImport(w, r) {
		return
	}
	if !o.adminOK(w, r) {
		return
	}
	route, ok := agentDockerBackupPath(r)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"the project backup route must be export or archives/{name}/download")
		return
	}
	if !o.dockerEnabledGate(w) {
		return
	}
	if route.export {
		o.proxyAgentDockerBackupExport(w, r, route.base, route.owner)
		return
	}
	o.proxyAgentDockerBackupDownload(w, r, route.base, route.owner, route.name)
}

func (o Options) proxyAgentDockerBackupExport(w http.ResponseWriter, r *http.Request,
	base, owner string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only POST is supported here")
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
		Method:    http.MethodPost,
		NodeID:    id,
		Path:      base + "/" + owner + "/export",
		RawQuery:  r.URL.RawQuery,
		Header:    forwardAgentHeaders(r.Header, agentWriteHeaders),
		Timeout:   agentDockerBackupExportTimeout,
		BodyBytes: body,
		Approval: &bff.ApprovalRequest{
			NodeID: id, Tool: agentDockerBackupTool,
			Risk: bff.ApprovalRiskWrite, Actor: agentWriteActor(r),
		},
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

func (o Options) proxyAgentDockerBackupDownload(w http.ResponseWriter, r *http.Request,
	base, owner, name string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only GET and HEAD are supported here")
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
		Path:     base + "/" + owner + "/archives/" + name + "/download",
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

// agentDockerBackupPath decodes the wildcard after /backups. Each segment is
// unescaped once when the request carries a RawPath, then checked for a dot
// segment, a slash or a control character. The agent repeats the check against
// its own directory.
func agentDockerBackupPath(r *http.Request) (agentDockerBackupRoute, bool) {
	rest := chi.URLParam(r, "*")
	if rest == "" {
		return agentDockerBackupRoute{}, false
	}
	segs := strings.Split(rest, "/")
	if len(segs) < 3 {
		return agentDockerBackupRoute{}, false
	}
	escaped := r.URL.RawPath != ""
	for i := range segs {
		value, ok := agentDockerBackupSegment(segs[i], escaped, false)
		if !ok {
			return agentDockerBackupRoute{}, false
		}
		segs[i] = value
	}
	base, ok := agentDockerBackupBase(segs[0])
	if !ok {
		return agentDockerBackupRoute{}, false
	}
	if !agentDockerBackupOwner(segs[1], base) {
		return agentDockerBackupRoute{}, false
	}
	switch {
	case len(segs) == 3 && segs[2] == "export":
		return agentDockerBackupRoute{export: true, base: base, owner: segs[1]}, true
	case len(segs) == 5 && segs[2] == "archives" && segs[4] == "download":
		if _, ok := agentDockerBackupSegment(segs[3], false, true); !ok {
			return agentDockerBackupRoute{}, false
		}
		return agentDockerBackupRoute{base: base, owner: segs[1], name: segs[3]}, true
	default:
		return agentDockerBackupRoute{}, false
	}
}

func agentDockerBackupBase(segment string) (string, bool) {
	switch segment {
	case "projects":
		return agentDockerBackupProjects, true
	case "containers":
		return agentDockerBackupContainers, true
	default:
		return "", false
	}
}

// agentDockerBackupOwner checks the second segment with the same grammar the
// agent uses: a Compose project name for projects, a Docker container ref for
// containers. Both are one path segment, so neither can become a traversal.
func agentDockerBackupOwner(value, base string) bool {
	if base == agentDockerBackupContainers {
		_, err := dockerctl.NormalizeContainerRef(value)
		return err == nil
	}
	return true
}

func agentDockerBackupSegment(raw string, escaped, archive bool) (string, bool) {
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
	for _, r := range value {
		if unicode.IsControl(r) || r == '\uFFFD' {
			return "", false
		}
	}
	if archive && !validAgentBackupArchiveName(value) {
		return "", false
	}
	return value, true
}

// validAgentBackupArchiveName accepts the two names the agent generates:
// <timestamp>.tar.gz and its encrypted <timestamp>.tar.gz.enc. The timestamp
// grammar stays the agent's job; this layer only refuses anything that is not
// one of those suffixes exactly once.
func validAgentBackupArchiveName(value string) bool {
	if strings.HasSuffix(value, ".tar.gz.enc") {
		return strings.Count(value, ".tar.gz") == 1
	}
	return strings.HasSuffix(value, ".tar.gz") && strings.Count(value, ".tar.gz") == 1
}
