package firewall

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"saopanel/pkg/protocol"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

type fakeHost struct {
	installed bool
	ufwActive bool
	other     string
	version   string
	systemctl bool

	mu         sync.Mutex
	rules      []protocol.FirewallManagedRule
	extraLines []string
	nextNumber int
	pending    map[string][]byte
	execCalls  [][]string
	dialCalls  []string
	dialOK     map[int]bool
	listCalls  int
	listHook   func(*fakeHost, int)
	failAdd    bool
	failDelete bool
	failWrite  bool
}

func newFakeHost() *fakeHost {
	return &fakeHost{
		installed: true, ufwActive: true, nextNumber: 1,
		version: "ufw 0.36.2\n", systemctl: true,
		pending: map[string][]byte{}, dialOK: map[int]bool{},
	}
}

func (h *fakeHost) LookPath(name string) (string, error) {
	if name != "ufw" {
		if name == "systemctl" && !h.systemctl {
			return "", errors.New("executable file not found")
		}
		return name, nil
	}
	if !h.installed {
		return "", errors.New("executable file not found")
	}
	return "/usr/sbin/ufw", nil
}

func (h *fakeHost) Run(_ context.Context, argv []string) (ExecResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.execCalls = append(h.execCalls, append([]string(nil), argv...))
	switch {
	case equalArgv(argv, "ufw", "--version"):
		return ExecResult{Stdout: h.version}, nil
	case equalArgv(argv, "ufw", "status"):
		return h.statusResult(), nil
	case equalArgv(argv, "ufw", "status", "numbered"):
		return h.numberedResult(), nil
	case len(argv) > 0 && argv[0] == "ufw" && argv[1] == "--force":
		return h.deleteResult(argv), nil
	case len(argv) > 0 && argv[0] == "ufw":
		return h.addResult(argv), nil
	case len(argv) == 3 && argv[0] == "systemctl" && argv[1] == "is-active":
		return h.serviceResult(argv[2]), nil
	default:
		return ExecResult{Stderr: "unexpected argv", ExitCode: 2}, nil
	}
}

func (h *fakeHost) statusResult() ExecResult {
	if h.ufwActive {
		return ExecResult{Stdout: "Status: active\n"}
	}
	return ExecResult{Stdout: "Status: inactive\n"}
}

func (h *fakeHost) numberedResult() ExecResult {
	h.listCalls++
	if h.listHook != nil {
		h.listHook(h, h.listCalls)
	}
	var b strings.Builder
	b.WriteString("Status: active\n\n")
	for _, line := range h.extraLines {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	for _, rule := range h.rules {
		fmt.Fprintf(&b, "[%2d] %d/%s  %s IN  %s # saopanel:%s\n",
			rule.Number, rule.Port, rule.Proto,
			strings.ToUpper(rule.Action), rule.Source, rule.ID)
	}
	return ExecResult{Stdout: b.String()}
}

func (h *fakeHost) addResult(argv []string) ExecResult {
	if h.failAdd {
		return ExecResult{Stderr: "add failed", ExitCode: 1}
	}
	rule, ok := parseAddArgv(argv)
	if !ok {
		return ExecResult{Stderr: "bad add argv", ExitCode: 2}
	}
	rule.Number = h.nextNumber
	h.nextNumber++
	h.rules = append(h.rules, rule)
	return ExecResult{}
}

func parseAddArgv(argv []string) (protocol.FirewallManagedRule, bool) {
	if len(argv) != 12 || argv[0] != "ufw" || argv[2] != "proto" ||
		argv[4] != "from" || argv[6] != "to" || argv[7] != "any" ||
		argv[8] != "port" || argv[10] != "comment" {
		return protocol.FirewallManagedRule{}, false
	}
	port, err := strconv.Atoi(argv[9])
	if err != nil {
		return protocol.FirewallManagedRule{}, false
	}
	if argv[1] != "allow" && argv[1] != "deny" {
		return protocol.FirewallManagedRule{}, false
	}
	if argv[3] != "tcp" && argv[3] != "udp" {
		return protocol.FirewallManagedRule{}, false
	}
	comment := strings.TrimPrefix(argv[11], "saopanel:")
	if !ValidID(comment) {
		return protocol.FirewallManagedRule{}, false
	}
	return protocol.FirewallManagedRule{
		ID: comment, Action: argv[1], Proto: argv[3], Port: port,
		Source: argv[5], Direction: "IN",
	}, true
}

func (h *fakeHost) deleteResult(argv []string) ExecResult {
	if h.failDelete {
		return ExecResult{Stderr: "delete failed", ExitCode: 1}
	}
	if len(argv) != 4 || argv[1] != "--force" || argv[2] != "delete" {
		return ExecResult{Stderr: "bad delete argv", ExitCode: 2}
	}
	number, err := strconv.Atoi(argv[3])
	if err != nil {
		return ExecResult{Stderr: "bad number", ExitCode: 2}
	}
	for i, rule := range h.rules {
		if rule.Number == number {
			h.rules = append(h.rules[:i], h.rules[i+1:]...)
			renumber(h.rules)
			return ExecResult{}
		}
	}
	return ExecResult{Stderr: "rule not found", ExitCode: 1}
}

func renumber(rules []protocol.FirewallManagedRule) {
	for i := range rules {
		rules[i].Number = i + 1
	}
}

func (h *fakeHost) serviceResult(unit string) ExecResult {
	if unit == h.other {
		return ExecResult{Stdout: "active\n"}
	}
	return ExecResult{Stdout: "inactive\n", ExitCode: 3}
}

func (h *fakeHost) Dial(_ context.Context, network, address string) (net.Conn, error) {
	h.mu.Lock()
	h.dialCalls = append(h.dialCalls, network+" "+address)
	h.mu.Unlock()
	_, portText, err := net.SplitHostPort(address)
	if err == nil {
		port, _ := strconv.Atoi(portText)
		if h.dialOK[port] {
			return fakeConn{}, nil
		}
	}
	return nil, errors.New("connection refused")
}

func (h *fakeHost) LoadPending() ([]PendingFile, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	names := make([]string, 0, len(h.pending))
	for name := range h.pending {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]PendingFile, 0, len(names))
	for _, name := range names {
		out = append(out, PendingFile{Name: name + ".json", Data: append([]byte(nil), h.pending[name]...)})
	}
	return out, nil
}

func (h *fakeHost) WritePending(name string, data []byte) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.failWrite {
		return errors.New("disk full")
	}
	h.pending[name] = append([]byte(nil), data...)
	return nil
}

func (h *fakeHost) pendingCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.pending)
}

func (h *fakeHost) addCallCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, argv := range h.execCalls {
		if len(argv) > 0 && argv[0] == "ufw" && len(argv) > 1 &&
			(argv[1] == "allow" || argv[1] == "deny") {
			n++
		}
	}
	return n
}

func equalArgv(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

type fakeConn struct{}

func (fakeConn) Read([]byte) (int, error)         { return 0, io.EOF }
func (fakeConn) Write(p []byte) (int, error)      { return len(p), nil }
func (fakeConn) Close() error                     { return nil }
func (fakeConn) LocalAddr() net.Addr              { return fakeAddr{} }
func (fakeConn) RemoteAddr() net.Addr             { return fakeAddr{} }
func (fakeConn) SetDeadline(time.Time) error      { return nil }
func (fakeConn) SetReadDeadline(time.Time) error  { return nil }
func (fakeConn) SetWriteDeadline(time.Time) error { return nil }

type fakeAddr struct{}

func (fakeAddr) Network() string { return "fake" }
func (fakeAddr) String() string  { return "fake" }
