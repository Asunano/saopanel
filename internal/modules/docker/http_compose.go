package docker

import (
	"context"
	"net/http"

	"saopanel/pkg/protocol"
)

func (m *Module) handleNetworks(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	query, _, limit, offset, err := parseListQuery(r, false)
	if err != nil {
		writeDockerError(w, err)
		return
	}
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.networks(ctx, query, limit, offset)
	})
}

func (m *Module) handleCompose(w http.ResponseWriter, r *http.Request) {
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.composeProjects(ctx)
	})
}

func (m *Module) handleComposeUp(w http.ResponseWriter, r *http.Request) {
	m.handleComposeAction(w, r, protocol.DockerActionComposeUp)
}

func (m *Module) handleComposeDown(w http.ResponseWriter, r *http.Request) {
	m.handleComposeAction(w, r, protocol.DockerActionComposeDown)
}

func (m *Module) handleComposeAction(w http.ResponseWriter, r *http.Request, action string) {
	project := r.PathValue("project")
	confirm := r.URL.Query().Get("confirm")
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.composeAction(ctx, action, project, confirm)
	})
}
