package firewallinventory

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"testing"
)

// fakeHost is the map-backed Host every test uses. Run checks the allowlist on
// every call, so a test fails the moment the inventory tries a write.
type fakeHost struct {
	t         *testing.T
	installed map[string]bool
	responses map[string]ExecResult
	files     map[string]string

	mu    sync.Mutex
	calls [][]string
}

func newFakeHost(t *testing.T) *fakeHost {
	t.Helper()
	return &fakeHost{t: t, installed: map[string]bool{},
		responses: map[string]ExecResult{}, files: map[string]string{}}
}

func argvKey(argv []string) string { return strings.Join(argv, "\x00") }

func (h *fakeHost) install(names ...string) {
	for _, name := range names {
		h.installed[name] = true
	}
}

func (h *fakeHost) set(argv []string, stdout string) {
	h.setResult(argv, ExecResult{Stdout: stdout})
}

func (h *fakeHost) setResult(argv []string, res ExecResult) {
	h.responses[argvKey(argv)] = res
}

func (h *fakeHost) setFile(path, content string) { h.files[path] = content }

func (h *fakeHost) LookPath(name string) (string, error) {
	if !IsAllowedBinary(name) {
		h.t.Errorf("LookPath(%q) is not an allowed binary", name)
	}
	if !h.installed[name] {
		return "", errors.New("executable file not found")
	}
	return "/usr/bin/" + name, nil
}

func (h *fakeHost) Run(_ context.Context, argv []string) (ExecResult, error) {
	if !ReadOnlyArgv(argv) {
		h.t.Errorf("Run(%q) is not read-only", strings.Join(argv, " "))
		return ExecResult{}, errors.New("refusing non-read command")
	}
	h.mu.Lock()
	h.calls = append(h.calls, append([]string(nil), argv...))
	h.mu.Unlock()
	if res, ok := h.responses[argvKey(argv)]; ok {
		return res, nil
	}
	return ExecResult{Stderr: "fixture has no response", ExitCode: 1}, nil
}

func (h *fakeHost) ReadFile(path string) ([]byte, error) {
	if !ReadableFile(path) {
		h.t.Errorf("ReadFile(%q) is not an allowed path", path)
	}
	if content, ok := h.files[path]; ok {
		return []byte(content), nil
	}
	return nil, errors.New("no such file")
}

func (h *fakeHost) callCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.calls)
}

func (h *fakeHost) callKeys() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.calls))
	for _, call := range h.calls {
		out = append(out, strings.Join(call, " "))
	}
	sort.Strings(out)
	return out
}

func findBackend(inv Inventory, name string) (Backend, bool) {
	for _, b := range inv.Backends {
		if b.Name == name {
			return b, true
		}
	}
	return Backend{}, false
}

func findRule(inv Inventory, ref string) (Rule, bool) {
	for _, rule := range inv.Rules {
		if rule.Ref == ref {
			return rule, true
		}
	}
	return Rule{}, false
}

func findDefault(inv Inventory, chain string) (Default, bool) {
	for _, def := range inv.Defaults {
		if def.Chain == chain {
			return def, true
		}
	}
	return Default{}, false
}

func inspectFixture(t *testing.T, host *fakeHost) Inventory {
	t.Helper()
	inv, err := New(Options{Host: host, Hostname: "test-host"}).Inspect(context.Background())
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	return inv
}
