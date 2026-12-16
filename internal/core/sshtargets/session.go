package sshtargets

// One live SSH terminal. The panel process owns the SSH client (an external
// host has no agent), but it never owns a shell: every byte is forwarded to the
// remote sshd's PTY. The session closes the whole jump chain when it ends.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"saopanel/internal/core/rt"
)

// Event is one thing the browser must render: output bytes or the final exit.
type Event struct {
	Type   string // output | exit
	Data   []byte
	Code   int
	Reason string
}

// Session is one remote PTY. Input/Resize/Close are safe from the WebSocket
// reader goroutine; Events is owned by the session and must be drained.
type Session struct {
	id       string
	targetID string
	view     View
	started  time.Time

	client *ssh.Client
	sess   *ssh.Session
	stdin  io.WriteCloser

	events chan Event
	done   chan struct{}

	service  *Service
	mu       sync.Mutex
	reason   string
	exitCode int
	bytes    int64
	once     sync.Once
}

const (
	sessionEventQueue = 256
	sessionReadChunk  = 32 * 1024
)

func (s *Session) ID() string           { return s.id }
func (s *Session) TargetID() string     { return s.targetID }
func (s *Session) View() View           { return s.view }
func (s *Session) Started() time.Time   { return s.started }
func (s *Session) Events() <-chan Event { return s.events }

// Done closes when the remote shell has exited and the session is detached.
// A bridge that could not receive the final event can still finish cleanly.
func (s *Session) Done() <-chan struct{} { return s.done }

// Exit reports the exit status and reason recorded by finish.
func (s *Session) Exit() (int, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exitCode, s.reason
}

func (s *Session) Input(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	if s.isDone() {
		return errors.New("ssh terminal is closed")
	}
	_, err := s.stdin.Write(data)
	return err
}

func (s *Session) Resize(cols, rows uint16) error {
	if s.isDone() {
		return errors.New("ssh terminal is closed")
	}
	return s.sess.WindowChange(int(rows), int(cols))
}

// Close asks the remote side to end and tears the chain down. Wait still owns
// the exit event and the map removal, so a caller does not need to.
func (s *Session) Close(reason string) {
	s.mu.Lock()
	if s.reason == "" {
		s.reason = reason
	}
	s.mu.Unlock()
	if s.stdin != nil {
		_ = s.stdin.Close()
	}
	if s.sess != nil {
		_ = s.sess.Signal(ssh.SIGTERM)
		_ = s.sess.Close()
	}
	if s.client != nil {
		_ = s.client.Close()
	}
}

func (s *Session) isDone() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

func (s *Session) reasonOr(fallback string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reason != "" {
		return s.reason
	}
	return fallback
}

func (s *Session) addBytes(n int) {
	s.mu.Lock()
	s.bytes += int64(n)
	s.mu.Unlock()
}

func (s *Session) ByteCount() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bytes
}

func (s *Session) emit(ev Event) bool {
	select {
	case s.events <- ev:
		return true
	case <-s.done:
		return false
	}
}

// newSession opens the remote PTY and shell, then starts the output and wait
// pumps. The caller owns the returned session and must drain Events.
func newSession(svc *Service, d *dialed, t Target, view View, id string, cols, rows uint16) (*Session, error) {
	sess, err := d.client.NewSession()
	if err != nil {
		return nil, dialFail("open session", err)
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		_ = sess.Close()
		return nil, dialFail("stdin", err)
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		_ = sess.Close()
		return nil, dialFail("stdout", err)
	}
	stderr, err := sess.StderrPipe()
	if err != nil {
		_ = sess.Close()
		return nil, dialFail("stderr", err)
	}
	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := sess.RequestPty("xterm-256color", int(rows), int(cols), modes); err != nil {
		_ = sess.Close()
		return nil, dialFail("request pty", err)
	}
	if err := sess.Shell(); err != nil {
		_ = sess.Close()
		return nil, dialFail("start shell", err)
	}
	s := &Session{
		id: id, targetID: t.ID, view: view, started: time.Now(),
		client: d.client, sess: sess, stdin: stdin,
		events: make(chan Event, sessionEventQueue), done: make(chan struct{}),
		service: svc,
	}
	rt.Go("ssh.terminal.out."+id, func(context.Context) { s.pump(stdout) })
	rt.Go("ssh.terminal.err."+id, func(context.Context) { s.pump(stderr) })
	rt.Go("ssh.terminal.wait."+id, func(context.Context) { s.wait() })
	return s, nil
}

func (s *Session) pump(r io.Reader) {
	buf := make([]byte, sessionReadChunk)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			s.addBytes(n)
			if !s.emit(Event{Type: "output", Data: append([]byte(nil), buf[:n]...)}) {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *Session) wait() {
	err := s.sess.Wait()
	code := sshExitCode(err)
	s.finish(s.reasonOr("ssh_exit"), code)
}

func (s *Session) finish(reason string, code int) {
	s.once.Do(func() {
		s.mu.Lock()
		s.exitCode = code
		if s.reason == "" {
			s.reason = reason
		}
		s.mu.Unlock()
		// The final event must never block cleanup: a dead consumer (a browser
		// that vanished, a test that stopped reading) would otherwise leak the
		// SSH client and its process slot forever.
		select {
		case s.events <- Event{Type: "exit", Code: code, Reason: reason}:
		default:
		}
		close(s.done)
		if s.stdin != nil {
			_ = s.stdin.Close()
		}
		if s.client != nil {
			_ = s.client.Close()
		}
		s.service.remove(s)
	})
}

func sshExitCode(err error) int {
	if err == nil {
		return 0
	}
	var exit *ssh.ExitError
	if errors.As(err, &exit) {
		return exit.ExitStatus()
	}
	return 1
}

func dialFail(step string, err error) error {
	return fmt.Errorf("%w: %s: %v", ErrUnreachable, step, err)
}
