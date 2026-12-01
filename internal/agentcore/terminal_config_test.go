package agentcore

// Long-duration terminal timers are a safety limit, so the parsing that
// decides them is pure and tested on every OS: production defaults must never
// be weakened by a bad environment value.

import (
	"testing"
	"time"
)

func TestTerminalDurationDefaults(t *testing.T) {
	t.Setenv(envTerminalIdle, "")
	t.Setenv(envTerminalLifetime, "")

	if got := terminalDuration(0, envTerminalIdle, defaultTerminalIdle); got != 10*time.Minute {
		t.Fatalf("idle default = %v, want 10m", got)
	}
	if got := terminalDuration(0, envTerminalLifetime, defaultTerminalLifetime); got != 30*time.Minute {
		t.Fatalf("lifetime default = %v, want 30m", got)
	}
}

func TestTerminalDurationEnvironment(t *testing.T) {
	t.Setenv(envTerminalIdle, "45s")
	t.Setenv(envTerminalLifetime, "90s")

	if got := terminalDuration(0, envTerminalIdle, defaultTerminalIdle); got != 45*time.Second {
		t.Fatalf("idle env = %v, want 45s", got)
	}
	if got := terminalDuration(0, envTerminalLifetime, defaultTerminalLifetime); got != 90*time.Second {
		t.Fatalf("lifetime env = %v, want 90s", got)
	}
}

func TestTerminalDurationIgnoresInvalidEnvironment(t *testing.T) {
	for _, raw := range []string{"banana", "0s", "-5m", "  "} {
		t.Setenv(envTerminalIdle, raw)
		if got := terminalDuration(0, envTerminalIdle, defaultTerminalIdle); got != defaultTerminalIdle {
			t.Fatalf("idle env %q = %v, want the default", raw, got)
		}
	}
}

func TestTerminalDurationExplicitWins(t *testing.T) {
	t.Setenv(envTerminalIdle, "45s")
	if got := terminalDuration(2*time.Minute, envTerminalIdle, defaultTerminalIdle); got != 2*time.Minute {
		t.Fatalf("explicit idle = %v, want 2m", got)
	}
}

func TestNewTerminalManagerReadsEnvironment(t *testing.T) {
	t.Setenv(envTerminalIdle, "45s")
	t.Setenv(envTerminalLifetime, "90s")
	m := newTerminalManager(Options{TerminalShell: "/bin/sh"})
	if m.idle != 45*time.Second || m.lifetime != 90*time.Second {
		t.Fatalf("manager timers = %v/%v, want 45s/90s", m.idle, m.lifetime)
	}

	// An explicit option is the test seam and must beat the environment.
	m = newTerminalManager(Options{
		TerminalShell: "/bin/sh", TerminalIdle: time.Minute, TerminalLifetime: 2 * time.Minute,
	})
	if m.idle != time.Minute || m.lifetime != 2*time.Minute {
		t.Fatalf("explicit manager timers = %v/%v", m.idle, m.lifetime)
	}
}
