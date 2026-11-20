package jobs

import (
	"strings"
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
