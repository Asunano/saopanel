package agentcore

// Real ufw E2E. It is skipped unless SAOPANEL_REAL_UFW_E2E=1 and the process
// is root, so the normal suite never mutates the host firewall. Run it only in
// a disposable VM/container.

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"saopanel/internal/firewall"
	"saopanel/pkg/protocol"
)

const realUFWEnv = "SAOPANEL_REAL_UFW_E2E"

var numberedRulePattern = regexp.MustCompile(`^\s*\[\s*(\d+)\]`)

func TestRealUFWE2E(t *testing.T) {
	if os.Getenv(realUFWEnv) != "1" {
		t.Skip("set " + realUFWEnv + "=1 on a disposable root Linux host")
	}
	if os.Geteuid() != 0 {
		t.Fatal("real ufw E2E must run as root")
	}
	root := t.TempDir()
	host := newRealUFWHost(t, root, "main")
	ctx := context.Background()
	logRealUFWVersion(t, ctx, host)
	assertUFWActive(t, ctx, host)
	insertUserRule(t, ctx, host)
	defer deleteUserRule(t, host)
	t.Run("main apply undo", func(t *testing.T) {
		runRealUFWMainFlow(t, ctx, host)
	})
	t.Run("guard rollback", func(t *testing.T) {
		runRealUFWGuardRollback(t, ctx, host)
	})
	t.Run("restart resume", func(t *testing.T) {
		runRealUFWRestartResume(t, ctx, root)
	})
	t.Run("delete failure", func(t *testing.T) {
		runRealUFWDeleteFailure(t, ctx, root)
	})
	assertUserRule(t, ctx, host)
	assertUFWActive(t, ctx, host)
}

func newRealUFWHost(t *testing.T, root, name string) *agentFirewallHost {
	t.Helper()
	state := filepath.Join(root, name, "security", "firewall")
	return newAgentFirewallHost(state)
}

func logRealUFWVersion(t *testing.T, ctx context.Context, host *agentFirewallHost) {
	t.Helper()
	if _, err := host.LookPath("ufw"); err != nil {
		t.Fatalf("ufw is not installed: %v", err)
	}
	res, err := host.Run(ctx, []string{"ufw", "--version"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("ufw --version: %+v err=%v", res, err)
	}
	t.Logf("ufw --version:\n%s", strings.TrimSpace(res.Stdout))
}

func assertUFWActive(t *testing.T, ctx context.Context, host *agentFirewallHost) {
	t.Helper()
	res, err := host.Run(ctx, []string{"ufw", "status"})
	if err != nil || res.ExitCode != 0 || !strings.Contains(res.Stdout, "Status: active") {
		t.Fatalf("ufw is not active: %+v err=%v", res, err)
	}
	t.Logf("ufw status:\n%s", strings.TrimSpace(res.Stdout))
}

func insertUserRule(t *testing.T, ctx context.Context, host *agentFirewallHost) {
	t.Helper()
	res, err := host.Run(ctx, []string{"ufw", "allow", "2222/tcp", "comment", "user-rule"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("insert user rule: %+v err=%v", res, err)
	}
	assertUserRule(t, ctx, host)
}

func deleteUserRule(t *testing.T, host *agentFirewallHost) {
	t.Helper()
	ctx := context.Background()
	for i := 0; i < 8; i++ {
		number, ok := numberedComment(realStatusNumbered(t, ctx, host), "# user-rule")
		if !ok {
			return
		}
		res, err := host.Run(ctx, []string{"ufw", "--force", "delete", strconv.Itoa(number)})
		if err != nil || res.ExitCode != 0 {
			t.Logf("cleanup user rule: %+v err=%v", res, err)
			return
		}
	}
	t.Log("cleanup user rule: too many matching rows")
}

func runRealUFWMainFlow(t *testing.T, ctx context.Context, host *agentFirewallHost) {
	t.Helper()
	m := firewall.New(firewall.Options{Host: host, UndoWindow: 2 * time.Second, Hostname: "e2e-host"})
	inspect, err := m.Inspect(ctx)
	if err != nil || !inspect.Available || len(inspect.Rules) != 0 {
		t.Fatalf("inspect before = %+v err=%v", inspect, err)
	}
	guardPort, closeGuard := openGuard(t)
	defer closeGuard()
	rule := realRule(t, "allow", "tcp", 443)
	req := protocol.FirewallRequest{Op: protocol.FirewallOpPlan, Rule: &rule, GuardPorts: []int{guardPort}}
	plan, err := m.Plan(ctx, req)
	if err != nil || plan.Plan == nil {
		t.Fatalf("plan = %+v err=%v", plan, err)
	}
	req.Op = protocol.FirewallOpSchedule
	scheduled, err := m.Schedule(ctx, req)
	if err != nil || scheduled.Change == nil || scheduled.Change.Status != protocol.FirewallStatusPending {
		t.Fatalf("schedule = %+v err=%v", scheduled, err)
	}
	t.Logf("scheduled change=%s effective_at=%s", scheduled.Change.ID, scheduled.Change.EffectiveAt)
	if markerPresent(realStatusNumbered(t, ctx, host), rule.ID) {
		t.Fatal("rule was written before the undo window elapsed")
	}
	time.Sleep(2200 * time.Millisecond)
	if err := m.Tick(ctx, time.Now()); err != nil {
		t.Fatalf("tick apply: %v", err)
	}
	assertChangeStatus(t, ctx, m, scheduled.Change.ID, protocol.FirewallStatusApplied)
	status := realStatusNumbered(t, ctx, host)
	t.Logf("ufw after apply:\n%s", status)
	if !markerPresent(status, rule.ID) {
		t.Fatalf("managed marker missing after apply:\n%s", status)
	}
	assertUserRule(t, ctx, host)
	undo, err := m.Undo(ctx, scheduled.Change.ID)
	if err != nil || undo.Change == nil || undo.Change.Status != protocol.FirewallStatusUndone {
		t.Fatalf("undo = %+v err=%v", undo, err)
	}
	assertMarkerAbsent(t, ctx, host, rule.ID)
	assertUserRule(t, ctx, host)
	assertUFWActive(t, ctx, host)
}

func runRealUFWGuardRollback(t *testing.T, ctx context.Context, host *agentFirewallHost) {
	t.Helper()
	m := firewall.New(firewall.Options{Host: host, UndoWindow: 2 * time.Second, Hostname: "e2e-host"})
	closedPort, closeClosed := openGuard(t)
	closeClosed()
	rule := realRule(t, "allow", "tcp", 8443)
	req := protocol.FirewallRequest{Op: protocol.FirewallOpSchedule, Rule: &rule, GuardPorts: []int{closedPort}}
	scheduled, err := m.Schedule(ctx, req)
	if err != nil {
		t.Fatalf("schedule rollback case: %v", err)
	}
	time.Sleep(2200 * time.Millisecond)
	if err := m.Tick(ctx, time.Now()); errorCodeOf(err) != protocol.CodeFirewallGuardFailed {
		t.Fatalf("tick rollback err = %v", err)
	}
	assertChangeStatus(t, ctx, m, scheduled.Change.ID, protocol.FirewallStatusRolledBack)
	assertMarkerAbsent(t, ctx, host, rule.ID)
	assertUserRule(t, ctx, host)
}

func runRealUFWRestartResume(t *testing.T, ctx context.Context, root string) {
	t.Helper()
	host := newRealUFWHost(t, root, "resume")
	guardPort, closeGuard := openGuard(t)
	defer closeGuard()
	rule := realRule(t, "allow", "tcp", 8080)
	first := firewall.New(firewall.Options{Host: host, UndoWindow: 2 * time.Second, Hostname: "e2e-host"})
	req := protocol.FirewallRequest{Op: protocol.FirewallOpSchedule, Rule: &rule, GuardPorts: []int{guardPort}}
	scheduled, err := first.Schedule(ctx, req)
	if err != nil {
		t.Fatalf("schedule resume case: %v", err)
	}
	files, err := host.LoadPending()
	if err != nil || len(files) != 1 {
		t.Fatalf("pending files = %d err=%v", len(files), err)
	}
	time.Sleep(2200 * time.Millisecond)
	second := firewall.New(firewall.Options{Host: host, UndoWindow: 2 * time.Second, Hostname: "e2e-host"})
	if err := second.Resume(ctx); err != nil {
		t.Fatalf("resume: %v", err)
	}
	assertChangeStatus(t, ctx, second, scheduled.Change.ID, protocol.FirewallStatusApplied)
	assertMarkerPresent(t, ctx, host, rule.ID)
	if _, err := second.Undo(ctx, scheduled.Change.ID); err != nil {
		t.Fatalf("undo resumed rule: %v", err)
	}
	assertUserRule(t, ctx, host)
}

func runRealUFWDeleteFailure(t *testing.T, ctx context.Context, root string) {
	t.Helper()
	realHost := newRealUFWHost(t, root, "delete-failure")
	host := &deleteFailingHost{real: realHost}
	m := firewall.New(firewall.Options{Host: host, UndoWindow: 2 * time.Second, Hostname: "e2e-host"})
	closedPort, closeClosed := openGuard(t)
	closeClosed()
	rule := realRule(t, "allow", "tcp", 9090)
	req := protocol.FirewallRequest{Op: protocol.FirewallOpSchedule, Rule: &rule, GuardPorts: []int{closedPort}}
	scheduled, err := m.Schedule(ctx, req)
	if err != nil {
		t.Fatalf("schedule delete-failure case: %v", err)
	}
	time.Sleep(2200 * time.Millisecond)
	if err := m.Tick(ctx, time.Now()); errorCodeOf(err) != protocol.CodeFirewallRollbackFailed {
		t.Fatalf("tick delete-failure err = %v", err)
	}
	got, err := m.Get(ctx, scheduled.Change.ID)
	if err != nil || got.Change == nil || got.Change.Status != protocol.FirewallStatusFailed ||
		got.Change.RolledBack || got.Change.ReasonCode != protocol.CodeFirewallRollbackFailed {
		t.Fatalf("failed change = %+v err=%v", got.Change, err)
	}
	assertMarkerPresent(t, ctx, realHost, rule.ID)
	cleanup := firewall.New(firewall.Options{Host: realHost, Hostname: "e2e-host"})
	if _, err := cleanup.Undo(ctx, scheduled.Change.ID); err != nil {
		t.Fatalf("cleanup failed rule: %v", err)
	}
	assertMarkerAbsent(t, ctx, realHost, rule.ID)
	assertUserRule(t, ctx, realHost)
}

type deleteFailingHost struct {
	real *agentFirewallHost
}

func (h *deleteFailingHost) LookPath(name string) (string, error) {
	return h.real.LookPath(name)
}

func (h *deleteFailingHost) Run(ctx context.Context, argv []string) (firewall.ExecResult, error) {
	if len(argv) >= 3 && argv[0] == "ufw" && argv[1] == "--force" && argv[2] == "delete" {
		return firewall.ExecResult{Stderr: "injected delete failure", ExitCode: 1}, nil
	}
	return h.real.Run(ctx, argv)
}

func (h *deleteFailingHost) Dial(ctx context.Context, network, address string) (net.Conn, error) {
	return h.real.Dial(ctx, network, address)
}

func (h *deleteFailingHost) LoadPending() ([]firewall.PendingFile, error) {
	return h.real.LoadPending()
}

func (h *deleteFailingHost) WritePending(name string, data []byte) error {
	return h.real.WritePending(name, data)
}

func realRule(t *testing.T, action, proto string, port int) protocol.FirewallRule {
	t.Helper()
	id, err := firewall.NewID()
	if err != nil {
		t.Fatal(err)
	}
	return protocol.FirewallRule{ID: id, Action: action, Proto: proto, Port: port, Source: "any"}
}

func openGuard(t *testing.T) (int, func()) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return ln.Addr().(*net.TCPAddr).Port, func() { _ = ln.Close() }
}

func realStatusNumbered(t *testing.T, ctx context.Context, host *agentFirewallHost) string {
	t.Helper()
	res, err := host.Run(ctx, []string{"ufw", "status", "numbered"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("ufw status numbered: %+v err=%v", res, err)
	}
	return res.Stdout
}

func assertChangeStatus(t *testing.T, ctx context.Context, m *firewall.Manager, id, want string) {
	t.Helper()
	res, err := m.Get(ctx, id)
	if err != nil || res.Change == nil || res.Change.Status != want {
		t.Fatalf("change %s = %+v err=%v, want %s", id, res.Change, err, want)
	}
}

func markerPresent(status, id string) bool {
	return strings.Contains(status, "# saopanel:"+id)
}

func assertMarkerPresent(t *testing.T, ctx context.Context, host *agentFirewallHost, id string) {
	t.Helper()
	status := realStatusNumbered(t, ctx, host)
	if !markerPresent(status, id) {
		t.Fatalf("managed marker %s missing:\n%s", id, status)
	}
}

func assertMarkerAbsent(t *testing.T, ctx context.Context, host *agentFirewallHost, id string) {
	t.Helper()
	status := realStatusNumbered(t, ctx, host)
	if markerPresent(status, id) {
		t.Fatalf("managed marker %s survived:\n%s", id, status)
	}
	t.Logf("ufw after undo/rollback:\n%s", status)
}

func assertUserRule(t *testing.T, ctx context.Context, host *agentFirewallHost) {
	t.Helper()
	status := realStatusNumbered(t, ctx, host)
	if !strings.Contains(status, "# user-rule") {
		t.Fatalf("user rule was removed:\n%s", status)
	}
}

func numberedComment(status, comment string) (int, bool) {
	for _, line := range strings.Split(status, "\n") {
		if !strings.Contains(line, comment) {
			continue
		}
		match := numberedRulePattern.FindStringSubmatch(line)
		if len(match) < 2 {
			continue
		}
		number, err := strconv.Atoi(match[1])
		return number, err == nil
	}
	return 0, false
}

func errorCodeOf(err error) string {
	var coded interface{ Code() string }
	if errors.As(err, &coded) {
		return coded.Code()
	}
	return ""
}
