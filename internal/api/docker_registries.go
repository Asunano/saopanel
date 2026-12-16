package api

// P10 T3: the panel-owned registry catalogue. These routes never reach the
// agent: a registry password is panel state, sealed in saopanel.db and never
// persisted on a node. Every route is administrator-only and the response never
// contains a password — only has_password.

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/dockerregistry"
)

const (
	apiPathDockerRegistries = "/v1/docker/registries"
	moduleDockerRegistry    = "docker"
	maxRegistryBodyBytes    = 64 << 10
)

func mountDockerRegistryRoutes(r chi.Router, o Options) {
	g := r.With(o.requireAdminSession)
	g.Get(apiPathDockerRegistries, o.handleDockerRegistryList)
	g.Post(apiPathDockerRegistries, o.handleDockerRegistryCreate)
	g.Put(apiPathDockerRegistries+"/{id}", o.handleDockerRegistryUpdate)
	g.Delete(apiPathDockerRegistries+"/{id}", o.handleDockerRegistryDelete)
}

type dockerRegistryRequest struct {
	URL      string `json:"url"`
	Name     string `json:"name"`
	Username string `json:"username"`
	Password string `json:"password"`
}

type dockerRegistryList struct {
	Registries []dockerregistry.View `json:"registries"`
}

type dockerRegistryOne struct {
	Registry dockerregistry.View `json:"registry"`
}

func (o Options) registries(w http.ResponseWriter) (*dockerregistry.Store, bool) {
	if o.Registries == nil {
		writeError(w, http.StatusServiceUnavailable, "docker_registry_unavailable",
			"registry storage is not wired on this panel")
		return nil, false
	}
	return o.Registries, true
}

func (o Options) handleDockerRegistryList(w http.ResponseWriter, r *http.Request) {
	store, ok := o.registries(w)
	if !ok {
		return
	}
	views, err := store.List(r.Context())
	if err != nil {
		o.Logger.Error("list docker registries", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "cannot list registries")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, dockerRegistryList{Registries: views})
}

func (o Options) handleDockerRegistryCreate(w http.ResponseWriter, r *http.Request) {
	store, ok := o.registries(w)
	if !ok {
		return
	}
	req, ok := decodeDockerRegistryBody(w, r)
	if !ok {
		return
	}
	view, err := store.Put(r.Context(), "", dockerregistry.Input{
		URL: req.URL, Name: req.Name, Username: req.Username, Password: req.Password,
		Actor: actorName(r),
	})
	if err != nil {
		o.writeDockerRegistryError(w, "create", err)
		return
	}
	o.emitDockerRegistryAudit(r, "docker.registry.created", view)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, dockerRegistryOne{Registry: view})
}

func (o Options) handleDockerRegistryUpdate(w http.ResponseWriter, r *http.Request) {
	store, ok := o.registries(w)
	if !ok {
		return
	}
	id, ok := dockerRegistryID(w, r)
	if !ok {
		return
	}
	req, ok := decodeDockerRegistryBody(w, r)
	if !ok {
		return
	}
	view, err := store.Put(r.Context(), id, dockerregistry.Input{
		URL: req.URL, Name: req.Name, Username: req.Username, Password: req.Password,
		Actor: actorName(r),
	})
	if err != nil {
		o.writeDockerRegistryError(w, "update", err)
		return
	}
	o.emitDockerRegistryAudit(r, "docker.registry.updated", view)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, dockerRegistryOne{Registry: view})
}

func (o Options) handleDockerRegistryDelete(w http.ResponseWriter, r *http.Request) {
	store, ok := o.registries(w)
	if !ok {
		return
	}
	id, ok := dockerRegistryID(w, r)
	if !ok {
		return
	}
	if err := store.Delete(r.Context(), id); err != nil {
		o.writeDockerRegistryError(w, "delete", err)
		return
	}
	audit.Emit(r.Context(), audit.Event{
		Event: "docker.registry.deleted", Module: moduleDockerRegistry,
		Actor: actorName(r), Extra: map[string]any{"registry_id": id},
	})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

func dockerRegistryID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" || len(id) > 64 || strings.ContainsAny(id, "/\\\x00\r\n") || id == "." || id == ".." {
		writeError(w, http.StatusUnprocessableEntity, "registry_invalid", "invalid registry id")
		return "", false
	}
	return id, true
}

func decodeDockerRegistryBody(w http.ResponseWriter, r *http.Request) (dockerRegistryRequest, bool) {
	var req dockerRegistryRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxRegistryBodyBytes)
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "invalid request body")
		return req, false
	}
	if len(req.Password) > 512 || strings.ContainsAny(req.Password, "\x00\r\n") {
		writeError(w, http.StatusUnprocessableEntity, "registry_invalid", "password is too long")
		return req, false
	}
	return req, true
}

func (o Options) emitDockerRegistryAudit(r *http.Request, event string, view dockerregistry.View) {
	// Metadata only: the URL, name and whether a credential is present. The
	// username is not secret but is unnecessary for reconciliation, and the
	// password never enters this struct at all.
	audit.Emit(r.Context(), audit.Event{
		Event: event, Module: moduleDockerRegistry, Actor: actorName(r),
		Extra: map[string]any{
			"registry_id": view.ID, "url": view.URL, "name": view.Name,
			"has_password": view.HasPassword, "builtin": view.Builtin,
		},
	})
}

func (o Options) writeDockerRegistryError(w http.ResponseWriter, action string, err error) {
	switch {
	case errors.Is(err, dockerregistry.ErrInvalidURL):
		writeError(w, http.StatusUnprocessableEntity, "registry_invalid",
			"仓库地址只能是 host[:port]，可带 https:// 前缀；单标签主机需要带端口，或写成 localhost")
	case errors.Is(err, dockerregistry.ErrDuplicate):
		writeError(w, http.StatusConflict, "registry_conflict", "这个仓库地址已经存在")
	case errors.Is(err, dockerregistry.ErrBuiltin):
		writeError(w, http.StatusConflict, "registry_builtin",
			"内置的 Docker Hub 仓库不能删除或修改地址，但可以保存凭据")
	case errors.Is(err, dockerregistry.ErrNotFound):
		writeError(w, http.StatusNotFound, "registry_not_found", "no such registry")
	case errors.Is(err, dockerregistry.ErrCiphertext):
		writeError(w, http.StatusServiceUnavailable, "registry_key_missing",
			"凭据不可解密：恢复 state/secrets/docker-registry.key")
	default:
		o.Logger.Error("docker registry "+action, "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "cannot "+action+" registry")
	}
}
