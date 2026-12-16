package api

// The container half of POST /api/v1/terminal/tickets. A host-shell ticket is
// unaffected; a ticket that names a container is a Docker write in another
// costume and must pass the same docker.enabled + docker.allowed_containers
// policy the v1 container writes pass. The allowlist is resolved against the
// container *name*, because the page addresses a container by id as often as by
// name. A target that cannot be resolved is refused: unlike a read, a terminal
// must not be handed a ticket on the assumption that the call will fail later.
// A stopped container is refused too, like the module path does, instead of
// failing at the WebSocket.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"

	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

// terminalTicketTarget extracts the container target from the ticket body.
// An empty string means the host shell. A body that is not a JSON object is
// forwarded untouched: the agent answers 422 before any ticket exists.
func terminalTicketTarget(body []byte) string {
	if len(bytes.TrimSpace(body)) == 0 {
		return ""
	}
	var req agentapi.TerminalTicketRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return ""
	}
	return strings.TrimSpace(req.Target)
}

// dockerTerminalTargetGate enforces the Docker policy for a container ticket.
// It runs after the bounded body read so the forwarded bytes and the approval
// hash stay exactly what the browser sent.
func (o Options) dockerTerminalTargetGate(w http.ResponseWriter, r *http.Request,
	nodeID, addr string, body []byte) bool {
	target := terminalTicketTarget(body)
	if target == "" {
		return true
	}
	if !o.dockerPolicyAllowed() {
		writeError(w, http.StatusServiceUnavailable, protocol.CodeDockerDisabled,
			"Docker 管理默认关闭；容器终端需要 docker.enabled: true 并配置白名单")
		return false
	}
	// The allowlist is applied to the container's resolved name, never to the
	// target as typed: an id that happens to match a prefix entry (db* against
	// db1234…) must not pass as a name. A ticket is a capability, so a target
	// that cannot be resolved is refused instead of being handed on.
	policy := o.Docker
	detail, resp, err := o.dockerContainerInspect(r.Context(), nodeID, addr, target, 0)
	if err != nil || resp.Status != 0 || detail.Name == "" {
		if policy.AllowAll {
			// Nothing to enforce without an allowlist; the run state is then
			// unknown and the WebSocket reports it, exactly as before.
			return true
		}
		// The target is not echoed: it is browser-supplied and may be long.
		writeError(w, http.StatusForbidden, "permission_denied",
			"无法确认该容器是否在 docker.allowed_containers 白名单，拒绝打开终端")
		return false
	}
	if !policy.AllowAll && !policy.Allows(detail.Name) && !detail.managedApp() {
		writeError(w, http.StatusForbidden, "permission_denied",
			"容器 "+detail.Name+" 不在 docker.allowed_containers 白名单")
		return false
	}
	if detail.State != "running" {
		writeError(w, http.StatusConflict, protocol.CodeDockerConflict,
			"容器 "+detail.Name+" 当前不是运行中，先启动再开终端")
		return false
	}
	return true
}
