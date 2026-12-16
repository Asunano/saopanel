package api

// GET /api/v1/docker/status is not the agent's runtime answer anymore. The page
// calls this route to decide whether Docker is even enabled for this panel, so
// the panel merges its own policy (enabled, reason) with the agent's runtime
// half (version, counts, socket). A disabled module answers 200 with
// enabled=false instead of a blank card or a 503, matching /api/docker/status.
//
// The route is mounted exactly over the generic "docker" read kind, so
// /v1/docker/host and the rest of the kind stay on the generic proxy.

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
	"saopanel/pkg/protocol"
)

const agentDockerStatusPath = "/v1/docker/status"

// mountAgentDockerStatusRoutes mounts the merged status in both address shapes.
func mountAgentDockerStatusRoutes(r chi.Router, o Options) {
	for _, prefix := range []string{"/nodes/{id}/v1/", "/v1/"} {
		r.HandleFunc(prefix+"docker/status", o.handleAgentDockerStatus)
	}
}

type dockerStatusEnvelope struct {
	OK    bool                         `json:"ok"`
	Data  protocol.DockerRuntimeStatus `json:"data"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

type dockerStatusOut struct {
	OK   bool                  `json:"ok"`
	Data protocol.DockerStatus `json:"data"`
}

// handleAgentDockerStatus answers the merged status. It answers 200 for a
// disabled module and for an unreachable daemon: both are data the page shows,
// not a proxy failure the browser cannot explain.
func (o Options) handleAgentDockerStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only GET and HEAD are supported here")
		return
	}
	if !o.adminOK(w, r) {
		return
	}
	status := protocol.DockerStatus{Enabled: o.dockerPolicyAllowed()}
	if !status.Enabled {
		status.ReasonCode = protocol.CodeDockerDisabled
		status.Reason = "Docker 管理默认关闭；设置 docker.enabled: true 并配置 docker.allowed_containers"
		writeJSON(w, http.StatusOK, dockerStatusOut{OK: true, Data: status})
		return
	}
	id, addr, httpStatus, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, httpStatus, code, msg)
		return
	}
	if o.BFF == nil {
		status.ReasonCode = protocol.CodeDockerUnavailable
		status.Reason = "节点 agent API 不可用"
		writeJSON(w, http.StatusOK, dockerStatusOut{OK: true, Data: status})
		return
	}
	status.NodeID = id
	runtime, reasonCode, reason := o.fetchDockerRuntime(r, id, addr)
	if reasonCode != "" {
		status.ReasonCode = reasonCode
		status.Reason = reason
		writeJSON(w, http.StatusOK, dockerStatusOut{OK: true, Data: status})
		return
	}
	status.Available = true
	status.Version = runtime.Version
	status.APIVersion = runtime.APIVersion
	status.ContainersTotal = runtime.ContainersTotal
	status.ContainersRunning = runtime.ContainersRunning
	status.Images = runtime.Images
	status.ComposeProjects = runtime.ComposeProjects
	if runtime.Socket != "" {
		status.Socket = runtime.Socket
	}
	writeJSON(w, http.StatusOK, dockerStatusOut{OK: true, Data: status})
}

// fetchDockerRuntime asks the agent for the runtime half. A transport failure
// and an agent error both become a reason pair the page can render; only a
// usable answer returns an empty reason. The budget is the Docker read budget,
// so the agent's own 20s action context is the one that decides, and a timeout
// is reported as a timeout instead of an unreachable daemon.
func (o Options) fetchDockerRuntime(r *http.Request, id, addr string) (
	protocol.DockerRuntimeStatus, string, string) {
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method:  http.MethodGet,
		NodeID:  id,
		Path:    agentDockerStatusPath,
		Header:  forwardAgentHeaders(r.Header, agentReadHeaders),
		Timeout: dockerReadTimeout,
	})
	if err != nil {
		if errors.Is(err, bff.ErrUpstreamTimeout) {
			return protocol.DockerRuntimeStatus{}, protocol.CodeDockerTimeout,
				"Docker daemon 响应超时，请稍后重试"
		}
		return protocol.DockerRuntimeStatus{}, protocol.CodeDockerUnavailable,
			"Docker daemon 不可达或节点 agent 未响应"
	}
	var env dockerStatusEnvelope
	if json.Unmarshal(resp.Body, &env) != nil || resp.Status < 200 || resp.Status >= 300 || !env.OK {
		code := env.Error.Code
		if code == "" {
			code = protocol.CodeDockerUnavailable
		}
		message := env.Error.Message
		if message == "" {
			message = "Docker daemon 没有返回可用状态"
		}
		return protocol.DockerRuntimeStatus{}, code, message
	}
	return env.Data, "", ""
}
