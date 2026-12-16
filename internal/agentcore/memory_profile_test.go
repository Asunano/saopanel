package agentcore

import (
	"runtime"
	"runtime/debug"
	"testing"

	"saopanel/pkg/protocol"
)

func (l *agentLink) welcomeTiny(tiny bool) {
	l.t.Helper()
	if err := l.conn.WriteJSON(protocol.Frame{Type: protocol.TypeWelcome, Welcome: &protocol.Welcome{
		NodeID: l.hello.Hello.NodeID, Tiny: tiny,
	}}); err != nil {
		l.t.Fatal(err)
	}
}

func patchProfileEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"GOMAXPROCS", "GOGC", "SAOPANEL_GOGC", "GOMEMLIMIT", "SAOPANEL_GOMEMLIMIT"} {
		t.Setenv(k, "")
	}
	oldProcs := runtime.GOMAXPROCS(0)
	oldGC := debug.SetGCPercent(-1)
	oldMem := debug.SetMemoryLimit(-1)
	t.Cleanup(func() {
		runtime.GOMAXPROCS(oldProcs)
		debug.SetGCPercent(oldGC)
		debug.SetMemoryLimit(oldMem)
	})
}

func currentGCPercent() int {
	p := debug.SetGCPercent(-1)
	debug.SetGCPercent(p)
	return p
}

func TestAgentWelcomeAppliesTinyProfile(t *testing.T) {
	patchProfileEnv(t)
	l := newAgentLink(t, Options{Token: "t", Version: "test"})
	defer l.stop()
	if l.agent.mem.isTiny() {
		t.Fatal("agent started tiny without -tiny or Welcome")
	}
	l.welcomeTiny(true)
	waitFor(t, "tiny profile applied", func() bool { return l.agent.mem.isTiny() })
	if got := currentGCPercent(); got != 25 {
		t.Fatalf("GOGC after tiny Welcome = %d, want 25", got)
	}
}

func TestAgentWelcomeWithoutTinyOverridesFallback(t *testing.T) {
	patchProfileEnv(t)
	l := newAgentLink(t, Options{Token: "t", Version: "test", Tiny: true})
	defer l.stop()
	if !l.agent.mem.isTiny() {
		t.Fatal("startup -tiny fallback was not applied")
	}
	// An old panel omits Tiny; the handshake must switch to standard.
	l.welcome(0, 0)
	waitFor(t, "standard profile applied", func() bool { return !l.agent.mem.isTiny() })
	if got := currentGCPercent(); got != 40 {
		t.Fatalf("GOGC after standard Welcome = %d, want 40", got)
	}
}
