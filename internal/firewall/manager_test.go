package firewall

import (
	"context"
	"strings"
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

func newTestManager(h *fakeHost, clock *fakeClock) *Manager {
	return New(Options{Host: h, Now: clock.Now, Hostname: "test-host"})
}

func testRule(action, proto string, port int, source string) protocol.FirewallRule {
	return protocol.FirewallRule{
		ID: testRuleID, Action: action, Proto: proto, Port: port, Source: source,
	}
}

func testRequest(rule protocol.FirewallRule, ports ...int) protocol.FirewallRequest {
	return protocol.FirewallRequest{
		Op: protocol.FirewallOpSchedule, Rule: &rule, GuardPorts: ports,
	}
}

func mustSchedule(t *testing.T, m *Manager, req protocol.FirewallRequest) protocol.FirewallResult {
	t.Helper()
	res, err := m.Schedule(context.Background(), req)
	if err != nil {
		t.Fatalf("schedule: %v", err)
	}
	if res.Change == nil || res.Change.Status != protocol.FirewallStatusPending {
		t.Fatalf("schedule result = %+v", res)
	}
	return res
}

func TestScheduleCancelRunsNoUFWWrite(t *testing.T) {
	h, clock := newFakeHost(), newFakeClock()
	m := newTestManager(h, clock)
	res := mustSchedule(t, m, testRequest(testRule("allow", "tcp", 443, "any"), 22))
	change := res.Change
	if !ValidID(change.ID) || change.UndoDeadline.Sub(change.CreatedAt) != UndoWindow {
		t.Fatalf("change = %+v", change)
	}
	if h.addCallCount() != 0 {
		t.Fatalf("schedule ran a write: %+v", h.execCalls)
	}
	before := len(h.execCalls)
	undo, err := m.Undo(context.Background(), change.ID)
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if undo.Change == nil || undo.Change.Status != protocol.FirewallStatusCancelled {
		t.Fatalf("undo = %+v", undo)
	}
	if len(h.execCalls) != before {
		t.Fatalf("cancel ran ufw commands: %+v", h.execCalls[before:])
	}
	if h.pendingCount() != 1 {
		t.Fatalf("cancelled state was not persisted")
	}
}

func TestDueApplyUsesFixedArgvAndGuards(t *testing.T) {
	h, clock := newFakeHost(), newFakeClock()
	h.dialOK[22] = true
	m := newTestManager(h, clock)
	rule := testRule("deny", "udp", 5353, "10.0.0.0/8")
	res := mustSchedule(t, m, testRequest(rule, 22))
	clock.Advance(UndoWindow)
	if err := m.Tick(context.Background(), clock.Now()); err != nil {
		t.Fatalf("tick: %v", err)
	}
	want := []string{
		"ufw", "deny", "proto", "udp", "from", "10.0.0.0/8",
		"to", "any", "port", "5353", "comment", "saopanel:" + testRuleID,
	}
	if !hasCall(h, want) {
		t.Fatalf("fixed argv missing: %+v", h.execCalls)
	}
	got, err := m.Get(context.Background(), res.Change.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Change.Status != protocol.FirewallStatusApplied || got.Change.AppliedAt == nil {
		t.Fatalf("change = %+v", got.Change)
	}
	if len(got.Change.GuardResults) != 1 || !got.Change.GuardResults[0].OK {
		t.Fatalf("guards = %+v", got.Change.GuardResults)
	}
	if len(h.dialCalls) == 0 || h.dialCalls[0] != "tcp4 127.0.0.1:22" {
		t.Fatalf("dial calls = %+v", h.dialCalls)
	}
}

func TestGuardFailureRollsBackMarkedRuleOnly(t *testing.T) {
	h, clock := newFakeHost(), newFakeClock()
	h.extraLines = []string{"[ 1] 22/tcp ALLOW IN Anywhere # operator ssh"}
	h.nextNumber = 2
	m := newTestManager(h, clock)
	res := mustSchedule(t, m, testRequest(testRule("allow", "tcp", 8443, "any"), 8443))
	clock.Advance(UndoWindow)
	err := m.Tick(context.Background(), clock.Now())
	if errorCode(err) != protocol.CodeFirewallGuardFailed {
		t.Fatalf("tick err = %v", err)
	}
	got, err := m.Get(context.Background(), res.Change.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Change.Status != protocol.FirewallStatusRolledBack || !got.Change.RolledBack {
		t.Fatalf("change = %+v", got.Change)
	}
	if len(h.rules) != 0 {
		t.Fatalf("marked rule survived rollback: %+v", h.rules)
	}
	if !hasCall(h, []string{"ufw", "--force", "delete", "2"}) {
		t.Fatalf("delete argv missing: %+v", h.execCalls)
	}
	if hasCall(h, []string{"ufw", "--force", "delete", "1"}) {
		t.Fatalf("unmarked rule was deleted: %+v", h.execCalls)
	}
}

func TestGuardRollbackDeleteFailureIsNotRolledBack(t *testing.T) {
	h, clock := newFakeHost(), newFakeClock()
	h.failDelete = true
	m := newTestManager(h, clock)
	res := mustSchedule(t, m, testRequest(testRule("allow", "tcp", 8443, "any"), 8443))
	clock.Advance(UndoWindow)
	err := m.Tick(context.Background(), clock.Now())
	if errorCode(err) != protocol.CodeFirewallRollbackFailed {
		t.Fatalf("tick err = %v", err)
	}
	got, getErr := m.Get(context.Background(), res.Change.ID)
	if getErr != nil {
		t.Fatal(getErr)
	}
	if got.Change.Status != protocol.FirewallStatusFailed || got.Change.RolledBack {
		t.Fatalf("change = %+v", got.Change)
	}
	if got.Change.ReasonCode != protocol.CodeFirewallRollbackFailed ||
		!strings.Contains(got.Change.Reason, "delete failed") {
		t.Fatalf("reason = %q code=%q", got.Change.Reason, got.Change.ReasonCode)
	}
	if len(h.rules) != 1 {
		t.Fatalf("rule unexpectedly removed: %+v", h.rules)
	}
	h.mu.Lock()
	h.failDelete = false
	h.mu.Unlock()
	undo, undoErr := m.Undo(context.Background(), res.Change.ID)
	if undoErr != nil || undo.Change == nil || undo.Change.Status != protocol.FirewallStatusUndone {
		t.Fatalf("cleanup undo = %+v err=%v", undo, undoErr)
	}
	if len(h.rules) != 0 {
		t.Fatalf("cleanup left rule: %+v", h.rules)
	}
}

func TestUndoAppliedDeletesExactMarker(t *testing.T) {
	h, clock := newFakeHost(), newFakeClock()
	h.extraLines = []string{"[ 1] 22/tcp ALLOW IN Anywhere # operator ssh"}
	h.nextNumber = 2
	h.dialOK[22] = true
	m := newTestManager(h, clock)
	res := mustSchedule(t, m, testRequest(testRule("allow", "tcp", 443, "any"), 22))
	clock.Advance(UndoWindow)
	if err := m.Tick(context.Background(), clock.Now()); err != nil {
		t.Fatal(err)
	}
	undo, err := m.Undo(context.Background(), res.Change.ID)
	if err != nil {
		t.Fatalf("undo: %v", err)
	}
	if undo.Change.Status != protocol.FirewallStatusUndone {
		t.Fatalf("change = %+v", undo.Change)
	}
	if len(h.rules) != 0 || !hasCall(h, []string{"ufw", "--force", "delete", "2"}) {
		t.Fatalf("rules=%+v calls=%+v", h.rules, h.execCalls)
	}
	if hasCall(h, []string{"ufw", "--force", "delete", "1"}) {
		t.Fatalf("unmarked rule was deleted: %+v", h.execCalls)
	}
}

func TestDeleteReReadsNumberBeforeWriting(t *testing.T) {
	h, clock := newFakeHost(), newFakeClock()
	h.dialOK[22] = true
	m := newTestManager(h, clock)
	res := mustSchedule(t, m, testRequest(testRule("allow", "tcp", 443, "any"), 22))
	clock.Advance(UndoWindow)
	if err := m.Tick(context.Background(), clock.Now()); err != nil {
		t.Fatal(err)
	}
	h.listCalls = 0
	h.listHook = func(host *fakeHost, call int) {
		if call == 2 && len(host.rules) == 1 {
			host.rules[0].Port = 9999
		}
	}
	if _, err := m.Undo(context.Background(), res.Change.ID); errorCode(err) != protocol.CodeFirewallRollbackFailed {
		t.Fatalf("undo err = %v", err)
	}
	if len(h.rules) != 1 {
		t.Fatalf("rule was deleted despite changed number: %+v", h.rules)
	}
	got, _ := m.Get(context.Background(), res.Change.ID)
	if got.Change.Status != protocol.FirewallStatusApplied {
		t.Fatalf("status = %s", got.Change.Status)
	}
}

func TestResumeWaitsOrAppliesOverdueChange(t *testing.T) {
	t.Run("before deadline", func(t *testing.T) {
		h, clock := newFakeHost(), newFakeClock()
		h.dialOK[22] = true
		first := newTestManager(h, clock)
		res := mustSchedule(t, first, testRequest(testRule("allow", "tcp", 443, "any"), 22))
		second := newTestManager(h, clock)
		if err := second.Resume(context.Background()); err != nil {
			t.Fatal(err)
		}
		if h.addCallCount() != 0 {
			t.Fatalf("resume applied early: %+v", h.execCalls)
		}
		clock.Advance(UndoWindow)
		if err := second.Tick(context.Background(), clock.Now()); err != nil {
			t.Fatal(err)
		}
		got, _ := second.Get(context.Background(), res.Change.ID)
		if got.Change.Status != protocol.FirewallStatusApplied {
			t.Fatalf("status = %s", got.Change.Status)
		}
	})
	t.Run("after deadline", func(t *testing.T) {
		h, clock := newFakeHost(), newFakeClock()
		h.dialOK[22] = true
		first := newTestManager(h, clock)
		res := mustSchedule(t, first, testRequest(testRule("allow", "tcp", 443, "any"), 22))
		clock.Advance(UndoWindow + time.Second)
		second := newTestManager(h, clock)
		if err := second.Resume(context.Background()); err != nil {
			t.Fatal(err)
		}
		got, _ := second.Get(context.Background(), res.Change.ID)
		if got.Change.Status != protocol.FirewallStatusApplied || h.addCallCount() != 1 {
			t.Fatalf("status=%s calls=%+v", got.Change.Status, h.execCalls)
		}
	})
}

func TestBackendVerdicts(t *testing.T) {
	rule := testRule("allow", "tcp", 443, "any")
	plan := func(h *fakeHost) error {
		_, err := newTestManager(h, newFakeClock()).Plan(context.Background(),
			protocol.FirewallRequest{Op: protocol.FirewallOpPlan, Rule: &rule, GuardPorts: []int{22}})
		return err
	}
	missing := newFakeHost()
	missing.installed = false
	if code := errorCode(plan(missing)); code != protocol.CodeFirewallUFWMissing {
		t.Fatalf("missing = %s", code)
	}
	inactive := newFakeHost()
	inactive.ufwActive = false
	if code := errorCode(plan(inactive)); code != protocol.CodeFirewallInactive {
		t.Fatalf("inactive = %s", code)
	}
	unsupported := newFakeHost()
	unsupported.ufwActive = false
	unsupported.other = "firewalld"
	if code := errorCode(plan(unsupported)); code != protocol.CodeFirewallBackendUnsupported {
		t.Fatalf("unsupported = %s", code)
	}
	old := newFakeHost()
	old.version = "ufw 0.34.1\n"
	if code := errorCode(plan(old)); code != protocol.CodeFirewallBackendUnsupported {
		t.Fatalf("old ufw = %s", code)
	}
	if got, err := newTestManager(old, newFakeClock()).Inspect(context.Background()); err != nil || got.Available || got.ReasonCode != protocol.CodeFirewallBackendUnsupported {
		t.Fatalf("old ufw inspect = %+v err=%v", got, err)
	}
	noSystemctl := newFakeHost()
	noSystemctl.ufwActive = false
	noSystemctl.systemctl = false
	if code := errorCode(plan(noSystemctl)); code != protocol.CodeFirewallInactive {
		t.Fatalf("missing systemctl = %s", code)
	}
	got, err := newTestManager(missing, newFakeClock()).Inspect(context.Background())
	if err != nil || got.Available || got.ReasonCode != protocol.CodeFirewallUFWMissing {
		t.Fatalf("inspect = %+v err=%v", got, err)
	}
}

func TestInspectListsOnlyMarkedRules(t *testing.T) {
	h, clock := newFakeHost(), newFakeClock()
	h.rules = []protocol.FirewallManagedRule{{
		Number: 1, ID: testRuleID, Action: "allow", Proto: "tcp",
		Port: 443, Source: "any", Direction: "IN",
	}}
	got, err := newTestManager(h, clock).Inspect(context.Background())
	if err != nil || !got.Available || len(got.Rules) != 1 || got.Rules[0].ID != testRuleID {
		t.Fatalf("inspect = %+v err=%v", got, err)
	}
}

func hasCall(h *fakeHost, want []string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, argv := range h.execCalls {
		if equalArgv(argv, want...) {
			return true
		}
	}
	return false
}

func TestFixedArgvHasNoShellTokens(t *testing.T) {
	rule, err := NormalizeRule(testRule("allow", "tcp", 443, "any"), true)
	if err != nil {
		t.Fatal(err)
	}
	argv := addRuleArgv(rule)
	joined := strings.Join(argv, " ")
	for _, bad := range []string{";", "sh -c", "$(", "`", "\n"} {
		if strings.Contains(joined, bad) {
			t.Fatalf("argv contains %q: %v", bad, argv)
		}
	}
}
