package jobs

import (
	"bytes"
	"os"
	"os/user"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestScopeUnitCarriesTheEnvelope pins M2-C §1: the numbers are not defaults a
// caller can talk around, and the slice is named.
func TestScopeUnitCarriesTheEnvelope(t *testing.T) {
	args := append([]string{"--scope", "--quiet"}, scopeUnitArgs("saopanel-job-j1", "/usr/local/bin/saopanel-agent", []string{"run-job", "--spec", "/tmp/spec.json"})...)
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--scope", "--quiet",
		"--unit=saopanel-job-j1",
		"--slice=saopanel-jobs",
		"-p MemoryMax=256M",
		"-p CPUQuota=50%",
		"-p RuntimeMaxSec=7200s",
		"-- /usr/local/bin/saopanel-agent run-job --spec /tmp/spec.json",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("scope argv %q is missing %q", joined, want)
		}
	}
}

// TestDetachedTimeoutIsCappedAtTwoHours: a task may ask for less; nothing may
// ask for more than the scope's RuntimeMax.
func TestDetachedTimeoutIsCappedAtTwoHours(t *testing.T) {
	cases := []struct {
		in   int
		want time.Duration
	}{
		{0, 2 * time.Hour},
		{30, 30 * time.Second},
		{3 * 3600, 2 * time.Hour},
		{-5, 2 * time.Hour},
	}
	for _, c := range cases {
		if got := (DetachedSpec{RuntimeMaxSec: c.in}).Timeout(); got != c.want {
			t.Fatalf("RuntimeMaxSec=%d → %s, want %s", c.in, got, c.want)
		}
	}
}

// TestWireRunCarriesArgsForNonAppKinds: an app job names only the app, but a
// cron or backup job has to carry what the child needs (M2-C §2).
func TestWireRunCarriesArgsForNonAppKinds(t *testing.T) {
	cron := wireRun(Job{ID: "j1", Kind: KindCronRun, Target: "task-1", Command: []string{"/bin/echo", "hi"}})
	if cron.App != "" || cron.Target != "task-1" || len(cron.Command) != 2 {
		t.Fatalf("cron wire run = %+v", cron)
	}
	app := wireRun(Job{ID: "j2", Kind: KindAppInstall, Target: "nginx"})
	if app.App != "nginx" || app.Target != "" {
		t.Fatalf("app wire run = %+v", app)
	}
}

// TestAScopeForAnotherUserDropsPrivilegesFirst: systemd-run's own --uid keeps
// the caller's supplementary groups, and the caller is a root agent. setpriv is
// the payload instead, with --clear-groups, so a saopanel job does not carry
// group 0.
func TestAScopeForAnotherUserDropsPrivilegesFirst(t *testing.T) {
	path, args, err := scopePayload("/usr/local/bin/saopanel-agent", []string{"run-job", "--spec", "/tmp/spec.json"}, "nobody")
	if err != nil {
		t.Fatalf("scopePayload: %v", err)
	}
	if path != setprivPath {
		t.Fatalf("path = %q, want %q", path, setprivPath)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--reuid=", "--regid=", "--clear-groups", "-- /usr/local/bin/saopanel-agent run-job --spec /tmp/spec.json"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("payload %q is missing %q", joined, want)
		}
	}
}

// TestScopeCanInitialiseDatabaseGroups: a database socket job must keep the
// service account's supplementary groups while still using an explicit
// setpriv boundary. The ordinary job path above still clears them.
func TestScopeCanInitialiseDatabaseGroups(t *testing.T) {
	path, args, err := scopePayloadWithGroups("/usr/local/bin/saopanel-agent", []string{"run-job"}, "nobody", true)
	if err != nil {
		t.Fatalf("scopePayload: %v", err)
	}
	if path != setprivPath {
		t.Fatalf("path = %q, want %q", path, setprivPath)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--init-groups") || strings.Contains(joined, "--clear-groups") {
		t.Fatalf("payload %q did not initialise groups", joined)
	}
}

// TestARootScopeKeepsTheAgentIdentity: root is the explicit exception, and it
// must not grow a setpriv hop that could be reconfigured by a path change.
func TestARootScopeKeepsTheAgentIdentity(t *testing.T) {
	for _, who := range []string{"", RunAsRoot} {
		path, args, err := scopePayload("/usr/local/bin/saopanel-agent", []string{"run-job"}, who)
		if err != nil {
			t.Fatal(err)
		}
		if path != "/usr/local/bin/saopanel-agent" || len(args) != 1 || args[0] != "run-job" {
			t.Fatalf("run_as %q: path=%q args=%v", who, path, args)
		}
	}
}

// TestAnUnknownRunAsIsRefusedBeforeSystemd: a typo must not fall back to the
// agent's identity.
func TestAnUnknownRunAsIsRefusedBeforeSystemd(t *testing.T) {
	if _, _, err := scopePayload("/bin/true", nil, "no-such-user-xyz"); err == nil {
		t.Fatal("an unknown run_as was accepted")
	}
}

// TestStartDirectScopeWhenThereIsNoManager: a container has no systemd-run, and
// a panel there must still be able to run a job. It gets a plain child in its
// own session, and the process says so instead of claiming an envelope.
func TestStartDirectScopeWhenThereIsNoManager(t *testing.T) {
	prev := systemdRun
	systemdRun = func() (string, bool) { return "", false }
	t.Cleanup(func() { systemdRun = prev })

	var out bytes.Buffer
	proc, err := StartScope(ScopeRequest{
		Unit: "saopanel-job-test", Path: "/bin/sh",
		Args: []string{"-c", "echo hello"}, Stdout: &out,
	})
	if err != nil {
		t.Fatalf("StartScope: %v", err)
	}
	if proc.Isolation() != "degraded" {
		t.Fatalf("isolation = %q, want degraded", proc.Isolation())
	}
	if err := proc.Wait(); err != nil {
		t.Fatalf("wait: %v", err)
	}
	if strings.TrimSpace(out.String()) != "hello" {
		t.Fatalf("output = %q", out.String())
	}
}

// TestStartDirectScopeWithRunAsDoesNotNeedSetpriv: a Docker deployment has no
// systemd-run and may also have no setpriv. The direct backend must drop to the
// requested account with syscall.Credential/GroupIds instead of failing while
// building a systemd payload it will never use.
func TestStartDirectScopeWithRunAsDoesNotNeedSetpriv(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("dropping to another uid requires root")
	}
	if _, err := user.Lookup("nobody"); err != nil {
		t.Skipf("nobody account unavailable: %v", err)
	}
	prev := systemdRun
	systemdRun = func() (string, bool) { return "", false }
	t.Cleanup(func() { systemdRun = prev })

	var out bytes.Buffer
	proc, err := StartScope(ScopeRequest{
		Unit: "saopanel-job-direct-user", Path: "/bin/sh",
		Args: []string{"-c", "echo direct-user"}, User: "nobody",
		InitGroups: true, Stdout: &out,
	})
	if err != nil {
		t.Fatalf("StartScope: %v", err)
	}
	if proc.Isolation() != "degraded" {
		t.Fatalf("isolation = %q, want degraded", proc.Isolation())
	}
	if err := proc.Wait(); err != nil {
		t.Fatalf("wait: %v", err)
	}
	if strings.TrimSpace(out.String()) != "direct-user" {
		t.Fatalf("output = %q", out.String())
	}
}

// TestDirectScopeKillsTheGroup: the job leads its own process group, so a
// cancel reaches what the job started, not just the shell that started it.
func TestDirectScopeKillsTheGroup(t *testing.T) {
	prev := systemdRun
	systemdRun = func() (string, bool) { return "", false }
	t.Cleanup(func() { systemdRun = prev })

	proc, err := StartScope(ScopeRequest{
		Unit: "saopanel-job-kill", Path: "/bin/sh",
		Args: []string{"-c", "sleep 30 & wait"},
	})
	if err != nil {
		t.Fatalf("StartScope: %v", err)
	}
	if err := proc.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("signal: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- proc.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = proc.Signal(syscall.SIGKILL)
		t.Fatal("the job survived SIGTERM")
	}
}
