package agentcore

import (
	"path/filepath"
	"testing"
)

func TestAgentRootUsesInstallRootAndFallsBack(t *testing.T) {
	root := filepath.Clean("/tmp/panel-root")
	if got := agentRoot(Options{Root: root, DataDir: "/tmp/agent-state"}); got != root {
		t.Fatalf("root = %q", got)
	}
	state := filepath.Clean("/tmp/agent-state")
	if got := agentRoot(Options{DataDir: state}); got != state {
		t.Fatalf("fallback = %q", got)
	}
}
