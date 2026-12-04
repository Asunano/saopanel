package docker

import (
	"context"
	"net/http"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// composeFileLimit is the body cap for a compose save. It is larger than the
// 16 KiB default because a compose file is a document, not a request.
const composeFileLimit = dockerctl.MaxComposeFile + 4<<10

type composeSaveRequest struct {
	Project string `json:"project,omitempty"`
	YAML    string `json:"yaml"`
}

func (m *Module) handleComposeCreate(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	var body composeSaveRequest
	if err := decodeJSONBodyLimit(w, r, &body, composeFileLimit); err != nil {
		writeDockerError(w, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"Compose 请求无效："+err.Error()))
		return
	}
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.saveCompose(ctx, body.Project, body.YAML)
	})
}

func (m *Module) handleComposeUpdate(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	var body composeSaveRequest
	if err := decodeJSONBodyLimit(w, r, &body, composeFileLimit); err != nil {
		writeDockerError(w, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"Compose 请求无效："+err.Error()))
		return
	}
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.saveCompose(ctx, r.PathValue("project"), body.YAML)
	})
}

func (m *Module) handleComposeFile(w http.ResponseWriter, r *http.Request) {
	project := r.PathValue("project")
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.composeFile(ctx, project)
	})
}

func (m *Module) handleComposeApply(w http.ResponseWriter, r *http.Request) {
	project := r.PathValue("project")
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.applyCompose(ctx, project)
	})
}

func (m *Module) handleComposeLogs(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	project := r.PathValue("project")
	tail, err := dockerctl.NormalizeTail(r.URL.Query().Get("tail"))
	if err != nil {
		writeDockerError(w, err)
		return
	}
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.composeLogs(ctx, project, tail)
	})
}

func (m *Module) handleComposeRemove(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	q := r.URL.Query()
	removeVolumes, err := parseBoolQuery(q.Get("remove_volumes"))
	if err != nil {
		writeDockerError(w, err)
		return
	}
	project := r.PathValue("project")
	confirm := q.Get("confirm")
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.removeCompose(ctx, project, confirm, removeVolumes)
	})
}
