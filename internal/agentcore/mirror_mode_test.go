package agentcore

import (
	"path/filepath"
	"testing"

	"saopanel/internal/jobs"
	"saopanel/pkg/protocol"
)

func TestAgentMirrorModeDefaultsAuto(t *testing.T) {
	if got := (&Agent{}).currentMirrorMode(); got != "auto" {
		t.Fatalf("zero-value agent mirror mode = %q, want auto", got)
	}
	var nilAgent *Agent
	if got := nilAgent.currentMirrorMode(); got != "auto" {
		t.Fatalf("nil agent mirror mode = %q, want auto", got)
	}
}

func TestAgentWelcomeAppliesMirrorMode(t *testing.T) {
	cases := []struct {
		name, field, want string
	}{
		{"direct", "direct", "direct"},
		{"mirror", " mirror ", "mirror"},
		{"auto", "auto", "auto"},
		{"omitted", "", "auto"},
		{"invalid", "bogus", "auto"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := newAgentLink(t, Options{Token: "t", Version: "test"})
			defer l.stop()
			initial := "mirror"
			if tc.want == "mirror" {
				initial = "direct"
			}
			l.agent.setMirrorMode(initial)
			if err := l.conn.WriteJSON(protocol.Frame{Type: protocol.TypeWelcome, Welcome: &protocol.Welcome{
				NodeID: l.hello.Hello.NodeID, MirrorMode: tc.field,
			}}); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "mirror mode "+tc.want, func() bool {
				return l.agent.currentMirrorMode() == tc.want
			})
		})
	}
}

func TestDetachedSpecCarriesMirrorMode(t *testing.T) {
	a := &Agent{}
	if got := a.detachedSpec(protocol.JobRun{ID: "j1", Kind: "app.install"}).MirrorMode; got != "auto" {
		t.Fatalf("default spec mirror mode = %q, want auto", got)
	}
	a.setMirrorMode("mirror")
	spec := a.detachedSpec(protocol.JobRun{ID: "j2", Kind: "app.install", App: "nginx"})
	if spec.MirrorMode != "mirror" {
		t.Fatalf("spec mirror mode = %q, want mirror", spec.MirrorMode)
	}
	path := filepath.Join(t.TempDir(), "spec.json")
	if err := jobs.WriteDetachedSpec(path, spec); err != nil {
		t.Fatal(err)
	}
	read, err := jobs.ReadDetachedSpec(path)
	if err != nil {
		t.Fatal(err)
	}
	if read.MirrorMode != "mirror" {
		t.Fatalf("round-tripped mirror mode = %q, want mirror", read.MirrorMode)
	}
}

func TestHandshakeMirrorModeReachesDetachedSpec(t *testing.T) {
	l := newAgentLink(t, Options{Token: "t", Version: "test"})
	defer l.stop()
	if err := l.conn.WriteJSON(protocol.Frame{Type: protocol.TypeWelcome, Welcome: &protocol.Welcome{
		NodeID: l.hello.Hello.NodeID, MirrorMode: "direct",
	}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "direct mirror mode applied", func() bool {
		return l.agent.currentMirrorMode() == "direct"
	})
	spec := l.agent.detachedSpec(protocol.JobRun{ID: "j1", Kind: "app.install"})
	if spec.MirrorMode != "direct" {
		t.Fatalf("detached spec mirror mode = %q, want direct", spec.MirrorMode)
	}
}
