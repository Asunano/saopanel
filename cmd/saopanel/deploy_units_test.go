package main

// P9-4: the terminal must be a full root shell. The agent unit is what used to
// make the host read-only (ProtectSystem=strict plus a ReadWritePaths
// allowlist); the panel's own unit stays sandboxed because the panel never runs
// a shell. This pins both halves of that split.
//
// L-2: the shell is a child in the agent's cgroup, so the agent unit must not
// carry MemoryHigh/MemoryMax/TasksMax either — those ceilings OOM-killed
// apt/builds. The panel keeps its own ceilings.

import (
	"os"
	"strings"
	"testing"
)

func TestAgentUnitsAllowRootShell(t *testing.T) {
	agentCeilings := []string{"MemoryHigh=", "MemoryMax=", "TasksMax="}
	for _, name := range []string{"saopanel-agent.service", "saopanel-agent-tiny.service"} {
		raw, err := os.ReadFile("../../deploy/systemd/" + name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		unit := string(raw)
		for _, want := range []string{"ProtectSystem=no", "ProtectHome=no", "PrivateTmp=no"} {
			if !strings.Contains(unit, want) {
				t.Errorf("%s is missing %q", name, want)
			}
		}
		for _, line := range strings.Split(unit, "\n") {
			if strings.HasPrefix(line, "ProtectSystem=strict") || strings.HasPrefix(line, "ProtectHome=read-only") {
				t.Errorf("%s still makes the host read-only", name)
			}
			for _, ceiling := range agentCeilings {
				if strings.HasPrefix(line, ceiling) {
					t.Errorf("%s caps the root shell with %q", name, line)
				}
			}
		}
	}
	for _, name := range []string{"saopanel.service", "saopanel-tiny.service"} {
		raw, err := os.ReadFile("../../deploy/systemd/" + name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		unit := string(raw)
		if !strings.Contains(unit, "ProtectSystem=strict") {
			t.Errorf("%s must keep the panel sandbox", name)
		}
		for _, want := range []string{"MemoryHigh=", "MemoryMax=", "TasksMax="} {
			if !strings.Contains(unit, want) {
				t.Errorf("%s must keep its own resource ceiling %q", name, want)
			}
		}
	}
	installer, err := os.ReadFile("../../deploy/install.sh")
	if err != nil {
		t.Fatalf("read installer: %v", err)
	}
	if !strings.Contains(string(installer), "ProtectSystem=no") {
		t.Error("install.sh does not generate the full-root agent unit")
	}
}
