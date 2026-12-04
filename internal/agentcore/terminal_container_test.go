package agentcore

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

type fakeExecRunner struct {
	server  io.ReadWriteCloser
	user    string
	exit    int
	running bool
	created []string
	shells  []string
	resizes [][2]uint16
	err     error
}

func (f *fakeExecRunner) CreateExec(_ context.Context, container, shell string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	f.created = append(f.created, container)
	f.shells = append(f.shells, shell)
	return "exec-1", nil
}

func (f *fakeExecRunner) StartExec(context.Context, string) (io.ReadWriteCloser, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.server, nil
}

func (f *fakeExecRunner) ResizeExec(_ context.Context, _ string, cols, rows uint16) error {
	f.resizes = append(f.resizes, [2]uint16{cols, rows})
	return nil
}

func (f *fakeExecRunner) ExecExit(context.Context, string) (bool, int, error) {
	return f.running, f.exit, nil
}

func (f *fakeExecRunner) ContainerUser(context.Context, string) (string, error) {
	return f.user, nil
}

func nextFrame(t *testing.T, out <-chan protocol.Frame) protocol.Frame {
	t.Helper()
	select {
	case frame := <-out:
		return frame
	case <-time.After(3 * time.Second):
		t.Fatal("no frame")
		return protocol.Frame{}
	}
}

func TestContainerTerminalStreamsAndEndsWithExitCode(t *testing.T) {
	container, agent := net.Pipe()
	runner := &fakeExecRunner{server: agent, exit: 3, user: "nobody"}
	m := newTerminalManager(Options{})
	m.exec = runner

	out := make(chan protocol.Frame, 32)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.handleOpen(ctx, out, protocol.TerminalOpen{ID: "c1", Target: "web-1", Shell: "bash"})

	opened := nextFrame(t, out)
	if opened.Type != protocol.TypeTerminalOpened || opened.TerminalOpened.Target != "web-1" ||
		opened.TerminalOpened.Shell != "/bin/bash" || opened.TerminalOpened.User != "nobody" ||
		opened.TerminalOpened.Root {
		t.Fatalf("opened = %+v", opened.TerminalOpened)
	}
	if len(runner.created) != 1 || runner.created[0] != "web-1" || runner.shells[0] != "bash" {
		t.Fatalf("exec = %+v %+v", runner.created, runner.shells)
	}

	go func() { _, _ = container.Write([]byte("hello from container")) }()
	if frame := nextFrame(t, out); frame.Type != protocol.TypeTerminalOutput ||
		string(frame.TerminalOutput.Data) != "hello from container" {
		t.Fatalf("output = %+v", frame.TerminalOutput)
	}

	m.resize("c1", 120, 40)
	if len(runner.resizes) != 1 || runner.resizes[0] != [2]uint16{120, 40} {
		t.Fatalf("resize = %+v", runner.resizes)
	}

	m.input("c1", []byte("ls\n"))
	buf := make([]byte, 8)
	_ = container.SetReadDeadline(time.Now().Add(2 * time.Second))
	if n, err := container.Read(buf); err != nil || string(buf[:n]) != "ls\n" {
		t.Fatalf("input reached the container as %q err=%v", buf[:n], err)
	}

	_ = container.Close()
	ended := nextFrame(t, out)
	if ended.Type != protocol.TypeTerminalExit || ended.TerminalExit.Code != 3 {
		t.Fatalf("exit = %+v", ended.TerminalExit)
	}
}

func TestContainerTerminalRejectsBadShellAndMissingWiring(t *testing.T) {
	out := make(chan protocol.Frame, 8)
	m := newTerminalManager(Options{})
	m.exec = &fakeExecRunner{}
	m.handleOpen(context.Background(), out, protocol.TerminalOpen{
		ID: "c2", Target: "web-1", Shell: "powershell",
	})
	if frame := nextFrame(t, out); frame.Type != protocol.TypeTerminalError ||
		frame.TerminalError.Code != "terminal_shell_invalid" {
		t.Fatalf("bad shell = %+v", frame.TerminalError)
	}

	unwired := newTerminalManager(Options{})
	unwired.handleOpen(context.Background(), out, protocol.TerminalOpen{ID: "c3", Target: "web-1"})
	if frame := nextFrame(t, out); frame.Type != protocol.TypeTerminalError ||
		frame.TerminalError.Code != "terminal_docker_unavailable" {
		t.Fatalf("unwired = %+v", frame.TerminalError)
	}
}
