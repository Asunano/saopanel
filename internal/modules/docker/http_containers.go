package docker

import (
	"context"
	"net/http"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

func (m *Module) handleContainers(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	all, err := parseBoolQuery(r.URL.Query().Get("all"))
	if err != nil {
		writeDockerError(w, err)
		return
	}
	query, state, limit, offset, err := parseListQuery(r, true)
	if err != nil {
		writeDockerError(w, err)
		return
	}
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.listContainers(ctx, all, query, state, limit, offset)
	})
}

func (m *Module) handleInspect(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.inspectContainer(ctx, id)
	})
}

// createRequest is the flat body the page posts: the same fields the AI tool
// accepts, so one shape is documented and validated in one place.
type createRequest struct {
	Image   string   `json:"image"`
	Name    string   `json:"name,omitempty"`
	Ports   []string `json:"ports,omitempty"`
	Env     []string `json:"env,omitempty"`
	Binds   []string `json:"binds,omitempty"`
	Restart string   `json:"restart,omitempty"`
	Cmd     []string `json:"cmd,omitempty"`
}

func (r createRequest) spec() *protocol.DockerCreateSpec {
	return &protocol.DockerCreateSpec{
		Image: r.Image, Name: r.Name, Ports: r.Ports, Env: r.Env,
		Binds: r.Binds, Restart: r.Restart, Cmd: r.Cmd,
	}
}

type renameRequest struct {
	Name string `json:"name"`
}

func (m *Module) handleCreate(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	var body createRequest
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeDockerError(w, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"容器创建请求无效："+err.Error()))
		return
	}
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.createContainer(ctx, body.spec())
	})
}

func (m *Module) handleRename(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	id := r.PathValue("id")
	var body renameRequest
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeDockerError(w, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"重命名请求无效："+err.Error()))
		return
	}
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.renameContainer(ctx, id, body.Name)
	})
}

func (m *Module) handleStart(w http.ResponseWriter, r *http.Request) {
	m.handleLifecycle(w, r, protocol.DockerActionStart)
}

func (m *Module) handleStop(w http.ResponseWriter, r *http.Request) {
	m.handleLifecycle(w, r, protocol.DockerActionStop)
}

func (m *Module) handleRestart(w http.ResponseWriter, r *http.Request) {
	m.handleLifecycle(w, r, protocol.DockerActionRestart)
}

func (m *Module) handleLifecycle(w http.ResponseWriter, r *http.Request, action string) {
	id := r.PathValue("id")
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.containerAction(ctx, action, id)
	})
}

func (m *Module) handleRemove(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	id := r.PathValue("id")
	q := r.URL.Query()
	force, err := parseBoolQuery(q.Get("force"))
	if err != nil {
		writeDockerError(w, err)
		return
	}
	confirm := q.Get("confirm")
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.removeContainer(ctx, id, confirm, force)
	})
}

func (m *Module) handleLogs(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	id := r.PathValue("id")
	tail, err := dockerctl.NormalizeTail(r.URL.Query().Get("tail"))
	if err != nil {
		writeDockerError(w, err)
		return
	}
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.logs(ctx, id, tail)
	})
}

func (m *Module) handleStats(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.stats(ctx, id)
	})
}
