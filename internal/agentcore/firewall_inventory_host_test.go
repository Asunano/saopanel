package agentcore

import (
	"context"
	"testing"
)

func TestAgentFirewallInventoryHostRejectsWritesAndPaths(t *testing.T) {
	h := newAgentFirewallInventoryHost()
	if _, err := h.LookPath("sh"); err == nil {
		t.Fatal("LookPath(sh) must be refused")
	}
	if _, err := h.Run(context.Background(), []string{"ufw", "allow", "22"}); err == nil {
		t.Fatal("Run(ufw allow) must be refused")
	}
	if _, err := h.Run(context.Background(), []string{"iptables", "-A", "INPUT", "-j", "ACCEPT"}); err == nil {
		t.Fatal("Run(iptables -A) must be refused")
	}
	if _, err := h.ReadFile("/etc/passwd"); err == nil {
		t.Fatal("ReadFile(/etc/passwd) must be refused")
	}
}
