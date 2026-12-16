package docker

// Container terminal tickets. The docker module owns the allowlist, the
// terminal module owns the socket and the one-use ticket, and neither imports
// the other: the composition root hands one an issuer.

import (
	"context"
	"net/http"
	"strings"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// TerminalIssuer mints a single-use ticket bound to one container. The terminal
// module implements it.
type TerminalIssuer interface {
	MintContainerTicket(r *http.Request, container, shell string) (string, time.Time, error)
}

// SetTerminal attaches the ticket issuer after both modules exist.
func (m *Module) SetTerminal(issuer TerminalIssuer) {
	m.mu.Lock()
	m.terminal = issuer
	m.mu.Unlock()
}

// AuthorizeContainer is the terminal module's socket-time re-check. It re-reads
// the container and applies the same allowedDetail rule handleTerminal used
// before minting, so a ticket can never open a shell on a container this module
// would not manage now. *terminal.Module's ContainerPolicy interface is this
// method.
func (m *Module) AuthorizeContainer(ctx context.Context, container string) error {
	detail, err := m.inspectContainer(ctx, container)
	if err != nil {
		return err
	}
	if !m.allowedDetail(detail) {
		return notAllowed(detail.Name)
	}
	return nil
}

func (m *Module) terminalIssuer() TerminalIssuer {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.terminal
}

type terminalRequest struct {
	Shell string `json:"shell"`
}

// handleTerminal is the only door to a container shell. It checks the container
// against the allowlist and the shell against the closed set before any ticket
// exists, so a ticket can never name a container the panel does not manage.
func (m *Module) handleTerminal(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	issuer := m.terminalIssuer()
	if issuer == nil {
		writeError(w, http.StatusServiceUnavailable, protocol.CodeDockerUnavailable,
			"终端模块未接线，无法打开容器终端")
		return
	}
	var body terminalRequest
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeDockerError(w, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"容器终端请求无效："+err.Error()))
		return
	}
	shell := strings.TrimSpace(body.Shell)
	if _, err := dockerctl.NormalizeExecShell(shell); err != nil {
		writeDockerError(w, err)
		return
	}
	detail, err := m.managedContainer(r.Context(), r.PathValue("id"))
	if err != nil {
		writeDockerError(w, err)
		return
	}
	if detail.State != "running" {
		writeDockerError(w, dockerctl.Coded(protocol.CodeDockerConflict,
			"容器 "+detail.Name+" 当前不是运行中，先启动再开终端"))
		return
	}
	ticket, expires, err := issuer.MintContainerTicket(r, detail.Name, shell)
	if err != nil {
		writeDockerError(w, dockerctl.Coded(protocol.CodeDockerError,
			"无法开容器终端票据："+err.Error()))
		return
	}
	dockerAudit(r.Context(), "docker.container.terminal", map[string]any{
		"container": detail.Name, "shell": shell,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"ticket":     ticket,
		"ws_path":    "/api/terminal/ws",
		"expires_in": int(time.Until(expires).Seconds()),
		"container":  detail.Name,
		"shell":      shell,
	})
}
