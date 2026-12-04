package docker

import (
	"context"
	"net/http"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

func (m *Module) handleImages(w http.ResponseWriter, r *http.Request) {
	// Disabled wins over query validation: the spec says every non-status route
	// answers docker_disabled, even when the client also sent a bad parameter.
	if !m.ready(w, r) {
		return
	}
	query, _, limit, offset, err := parseListQuery(r, false)
	if err != nil {
		writeDockerError(w, err)
		return
	}
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.images(ctx, query, limit, offset)
	})
}

func (m *Module) handlePull(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	var body pullRequest
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeDockerError(w, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"镜像拉取请求无效："+err.Error()))
		return
	}
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.pull(ctx, body.Reference)
	})
}

// handlePullAsync starts a pull and returns at once; the page polls
// /images/pull/status for phase and bytes.
func (m *Module) handlePullAsync(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	var body pullRequest
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeDockerError(w, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"镜像拉取请求无效："+err.Error()))
		return
	}
	out, err := m.startPull(r.Context(), body.Reference)
	if err != nil {
		writeDockerError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, out)
}

func (m *Module) handlePullStatus(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	out, err := m.pullStatus(r.Context())
	if err != nil {
		writeDockerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handlePullCancel(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	out, err := m.cancelPull(r.Context())
	if err != nil {
		writeDockerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handlePrune(w http.ResponseWriter, r *http.Request) {
	confirm := r.URL.Query().Get("confirm")
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.prune(ctx, confirm)
	})
}

func (m *Module) handleImageRemove(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	ref := r.PathValue("id")
	q := r.URL.Query()
	force, err := parseBoolQuery(q.Get("force"))
	if err != nil {
		writeDockerError(w, err)
		return
	}
	confirm := q.Get("confirm")
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.removeImage(ctx, ref, confirm, force)
	})
}
