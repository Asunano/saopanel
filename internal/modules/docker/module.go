// Package docker is the panel-facing host container module.
//
// It manages the local Docker Engine through the node agent's fixed
// docker.manage tool. The panel never mounts or reads the Docker socket itself:
// the agent is the privileged half. The module is always registered so the UI
// can explain that Docker is off, but it publishes no tools and refuses every
// management call until docker.enabled is true.
//
// v1 is deliberately local/co-located: the node hub picks its most recently
// active node, not an operator-selected remote node.
package docker

import (
	"context"
	"net/http"
	"strings"
	"sync"

	"saopanel/internal/core/registry"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/tool"
)

// Name is the module id and HTTP mount (/api/docker).
const Name = "docker"

// Deps is the deployment-level Docker policy. It is read-only after startup.
type Deps struct {
	// Root is the panel's installation root. It names the export directory a
	// download is served from; build/load archives now arrive through the
	// agent's own /v1/images/uploads inbox, so the panel never stages them.
	Root              string
	Enabled           bool
	Socket            string
	AllowedContainers []string
	AllowAll          bool
}

// Module implements registry.Module.
type Module struct {
	mu       sync.RWMutex
	deps     Deps
	call     Caller
	terminal TerminalIssuer
}

// New builds the module. The zero value is disabled, which is the safe default.
func New(d Deps) *Module {
	if strings.TrimSpace(d.Socket) == "" {
		d.Socket = dockerctl.DefaultSocket
	}
	return &Module{deps: d}
}

func (*Module) Name() string { return Name }

func (*Module) Meta() registry.Meta {
	return registry.Meta{Title: "容器", Icon: "box", Order: 120, Group: "站点"}
}

func (*Module) Depends() []string { return nil }

func (*Module) Register(*registry.Registry) error { return nil }
func (*Module) Start(context.Context) error       { return nil }
func (*Module) Stop(context.Context) error        { return nil }

// Routes declares the built-in Docker page. The page is visible while the
// module is disabled so the operator can see why it is off.
func (*Module) Routes() []registry.Route {
	return []registry.Route{{
		Path: "/docker", Title: "容器", Kind: registry.RouteBuiltin, Component: "docker",
	}}
}

// Resources names the containers this module intends to manage. The allowlist
// itself is enforced in every write path; this declaration is the positive
// capability list visible to the invoke layer.
func (m *Module) Resources() tool.Resources {
	if !m.deps.Enabled {
		return tool.Resources{}
	}
	return tool.Resources{Containers: append([]string{}, m.deps.AllowedContainers...)}
}

// HTTP serves /api/docker. Status remains readable while disabled; every other
// route answers docker_disabled.
func (m *Module) HTTP() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", m.handleStatus)
	mux.HandleFunc("GET /host", m.handleHost)
	mux.HandleFunc("POST /install", m.handleInstall)
	mux.HandleFunc("GET /containers", m.handleContainers)
	mux.HandleFunc("GET /containers/{id}", m.handleInspect)
	mux.HandleFunc("POST /containers", m.handleCreate)
	mux.HandleFunc("POST /containers/{id}/rename", m.handleRename)
	mux.HandleFunc("POST /containers/{id}/terminal", m.handleTerminal)
	mux.HandleFunc("POST /containers/{id}/start", m.handleStart)
	mux.HandleFunc("POST /containers/{id}/stop", m.handleStop)
	mux.HandleFunc("POST /containers/{id}/restart", m.handleRestart)
	mux.HandleFunc("DELETE /containers/{id}", m.handleRemove)
	mux.HandleFunc("GET /containers/{id}/logs", m.handleLogs)
	mux.HandleFunc("GET /containers/{id}/stats", m.handleStats)
	mux.HandleFunc("GET /images", m.handleImages)
	mux.HandleFunc("POST /images/tag", m.handleImageTag)
	mux.HandleFunc("POST /images/push", m.handleImagePush)
	mux.HandleFunc("GET /images/push/status", m.handlePushStatus)
	mux.HandleFunc("POST /images/push/cancel", m.handlePushCancel)
	mux.HandleFunc("POST /images/save", m.handleImageSave)
	mux.HandleFunc("GET /images/export", m.handleImageExport)
	mux.HandleFunc("POST /images/load", m.handleImageLoad)
	mux.HandleFunc("POST /images/build", m.handleImageBuild)
	mux.HandleFunc("GET /images/build/status", m.handleBuildStatus)
	mux.HandleFunc("POST /images/build/cancel", m.handleBuildCancel)
	mux.HandleFunc("POST /images/pull", m.handlePull)
	mux.HandleFunc("POST /images/pull/async", m.handlePullAsync)
	mux.HandleFunc("GET /images/pull/status", m.handlePullStatus)
	mux.HandleFunc("POST /images/pull/cancel", m.handlePullCancel)
	mux.HandleFunc("POST /images/prune", m.handlePrune)
	mux.HandleFunc("DELETE /images/{id}", m.handleImageRemove)
	mux.HandleFunc("GET /networks", m.handleNetworks)
	mux.HandleFunc("POST /networks", m.handleNetworkCreate)
	mux.HandleFunc("DELETE /networks/{id}", m.handleNetworkRemove)
	mux.HandleFunc("GET /volumes", m.handleVolumes)
	mux.HandleFunc("POST /volumes", m.handleVolumeCreate)
	mux.HandleFunc("DELETE /volumes/{name}", m.handleVolumeRemove)
	mux.HandleFunc("GET /compose", m.handleCompose)
	mux.HandleFunc("GET /compose/storage", m.handleComposeStorage)
	mux.HandleFunc("POST /compose", m.handleComposeCreate)
	mux.HandleFunc("PUT /compose/{project}", m.handleComposeUpdate)
	mux.HandleFunc("GET /compose/{project}/file", m.handleComposeFile)
	mux.HandleFunc("POST /compose/{project}/apply", m.handleComposeApply)
	mux.HandleFunc("GET /compose/{project}/logs", m.handleComposeLogs)
	mux.HandleFunc("DELETE /compose/{project}", m.handleComposeRemove)
	mux.HandleFunc("POST /compose/{project}/up", m.handleComposeUp)
	mux.HandleFunc("POST /compose/{project}/down", m.handleComposeDown)
	return mux
}

func (m *Module) enabled() bool { return m.deps.Enabled }

func (m *Module) allowAll() bool { return m.deps.AllowAll }

func (m *Module) socket() string {
	if strings.TrimSpace(m.deps.Socket) == "" {
		return dockerctl.DefaultSocket
	}
	return m.deps.Socket
}

func (m *Module) allowedContainers() []string {
	return m.deps.AllowedContainers
}
