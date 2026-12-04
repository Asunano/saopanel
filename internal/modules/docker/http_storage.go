package docker

import (
	"context"
	"net/http"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

type storageCreateRequest struct {
	Name   string `json:"name"`
	Driver string `json:"driver,omitempty"`
}

func (m *Module) handleVolumes(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	query, _, limit, offset, err := parseListQuery(r, false)
	if err != nil {
		writeDockerError(w, err)
		return
	}
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.volumes(ctx, query, limit, offset)
	})
}

func (m *Module) handleVolumeCreate(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	var body storageCreateRequest
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeDockerError(w, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"存储卷创建请求无效："+err.Error()))
		return
	}
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.createVolume(ctx, body.Name)
	})
}

func (m *Module) handleVolumeRemove(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	name := r.PathValue("name")
	q := r.URL.Query()
	force, err := parseBoolQuery(q.Get("force"))
	if err != nil {
		writeDockerError(w, err)
		return
	}
	confirm := q.Get("confirm")
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.removeVolume(ctx, name, confirm, force)
	})
}

func (m *Module) handleNetworkCreate(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	var body storageCreateRequest
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeDockerError(w, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"网络创建请求无效："+err.Error()))
		return
	}
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.createNetwork(ctx, body.Name, body.Driver)
	})
}

func (m *Module) handleNetworkRemove(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	id := r.PathValue("id")
	confirm := r.URL.Query().Get("confirm")
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.removeNetwork(ctx, id, confirm)
	})
}
