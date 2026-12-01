package security

import (
	"context"
	"testing"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/registry"
	"saopanel/pkg/tool"
)

func TestModuleRegistersRouteAndReadOnlyTools(t *testing.T) {
	reg := registry.New()
	m := New(Deps{})
	if err := reg.Register(m); err != nil {
		t.Fatal(err)
	}
	routes := m.Routes()
	if len(routes) != 1 || routes[0].Component != "security" || routes[0].Path != "/security" {
		t.Fatalf("routes = %+v", routes)
	}
	want := map[string]tool.Risk{
		"sec.ports":                tool.RiskRead,
		"sec.ssh.audit":            tool.RiskRead,
		"sec.baseline":             tool.RiskRead,
		"sec.firewall.status":      tool.RiskRead,
		"sec.firewall.rules":       tool.RiskRead,
		"sec.firewall.plan":        tool.RiskRead,
		"sec.firewall.change":      tool.RiskRead,
		"sec.firewall.allow":       tool.RiskWrite,
		"sec.firewall.deny":        tool.RiskWrite,
		"sec.firewall.delete_rule": tool.RiskDestructive,
		"sec.ssh.harden.plan":      tool.RiskRead,
		"sec.ssh.harden":           tool.RiskDestructive,
		"sec.logins":               tool.RiskRead,
		"sec.2fa.status":           tool.RiskRead,
	}
	for name, risk := range want {
		owner, tl, ok := reg.FindTool(name)
		if !ok {
			t.Fatalf("tool %s not registered", name)
		}
		if owner != ToolNamespace || tl.Risk != risk {
			t.Fatalf("%s = owner %q risk %v want %v", name, owner, tl.Risk, risk)
		}
		if tl.Call == nil {
			t.Fatalf("%s is not callable", name)
		}
	}
	if len(m.Resources().Roots) == 0 || len(m.Resources().Binaries) == 0 {
		t.Fatal("security must declare its read-only roots and binaries")
	}
}

func TestDisabledModuleRejectsToolCall(t *testing.T) {
	reg := registry.New()
	m := New(Deps{})
	if err := reg.Register(m); err != nil {
		t.Fatal(err)
	}
	if err := reg.Disable(Name); err != nil {
		t.Fatal(err)
	}
	ctx := approval.WithRole(context.Background(), "admin")
	if _, err := m.toolPorts(ctx, nil); codeOf(err) != CodeModuleOff {
		t.Fatalf("disabled tool error = %v", err)
	}
}
