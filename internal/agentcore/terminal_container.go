package agentcore

// Container terminals are the same session object with a different byte stream:
// instead of a local shell on a PTY, the agent attaches to a Docker exec. The
// panel still only writes bytes; the container and the shell name come from a
// closed set and are validated here as well.

import (
	"context"
	"io"
	"strings"
	"time"

	"saopanel/internal/dockerctl"
)

// execRunner is the Docker subset a container terminal needs. *dockerctl.Client
// satisfies it; tests use a fake.
type execRunner interface {
	CreateExec(ctx context.Context, container, shell string) (string, error)
	StartExec(ctx context.Context, execID string) (io.ReadWriteCloser, error)
	ResizeExec(ctx context.Context, execID string, cols, rows uint16) error
	ExecExit(ctx context.Context, execID string) (bool, int, error)
	// ContainerUser is the image's configured user, so the page can say whether
	// the session is privileged instead of guessing.
	ContainerUser(ctx context.Context, container string) (string, error)
}

const containerExecTimeout = 20 * time.Second

// containerExec is the handle a container session keeps: the exec id, so resize
// and the exit code can be asked for, and the container name for the audit line.
type containerExec struct {
	runner    execRunner
	id        string
	target    string
	shellPath string
}

// startContainer attaches to one exec. It never starts a host shell as a
// fallback: "no such container" must be visible, not silently different.
func (t *agentTerminal) startContainer() error {
	if t.manager.exec == nil {
		return codedTerminalError("terminal_docker_unavailable",
			"Docker 没有接线到终端，无法打开容器会话")
	}
	shellPath, err := dockerctl.NormalizeExecShell(t.shellReq)
	if err != nil {
		return codedTerminalError("terminal_shell_invalid", err.Error())
	}
	ctx, cancel := context.WithTimeout(context.Background(), containerExecTimeout)
	defer cancel()
	execID, err := t.manager.exec.CreateExec(ctx, t.target, t.shellReq)
	if err != nil {
		return codedTerminalError("terminal_container_failed", containerExecMessage(err))
	}
	stream, err := t.manager.exec.StartExec(ctx, execID)
	if err != nil {
		return codedTerminalError("terminal_container_failed", containerExecMessage(err))
	}
	t.exec = &containerExec{runner: t.manager.exec, id: execID, target: t.target, shellPath: shellPath}
	t.io = stream
	t.user, t.root = containerIdentity(ctx, t.manager.exec, t.target)
	t.shellName = shellPath
	t.touch()
	return nil
}

// containerIdentity reports the user the exec runs as. Docker defaults to root
// when the image sets none, and the page must not claim root for an image that
// dropped privileges.
func containerIdentity(ctx context.Context, runner execRunner, target string) (string, bool) {
	user, err := runner.ContainerUser(ctx, target)
	if err != nil || strings.TrimSpace(user) == "" {
		return "root", true
	}
	user = strings.TrimSpace(user)
	name := user
	if idx := strings.IndexByte(user, ':'); idx > 0 {
		name = user[:idx]
	}
	return user, name == "root" || name == "0"
}

func containerExecMessage(err error) string {
	if code := dockerctl.CodeOf(err); code != "" {
		return err.Error()
	}
	return "无法打开容器终端：" + err.Error()
}

// resize asks the daemon to resize the exec TTY.
func (t *agentTerminal) resize(cols, rows uint16) error {
	if t.exec == nil {
		return resizePTY(t.ptmx, cols, rows)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := t.exec.runner.ResizeExec(ctx, t.exec.id, cols, rows); err != nil {
		return err
	}
	t.mu.Lock()
	t.cols, t.rows = cols, rows
	t.mu.Unlock()
	return nil
}

// waitContainer blocks until the exec stream ends, then reports its exit code.
func (t *agentTerminal) waitContainer() int {
	<-t.streamDone
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	running, code, err := t.exec.runner.ExecExit(ctx, t.exec.id)
	if err != nil || running {
		return 0
	}
	return code
}
