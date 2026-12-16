package auth

import (
	"testing"

	"saopanel/pkg/tool"
)

func TestCanRoleMatrix(t *testing.T) {
	tests := []struct {
		role string
		risk tool.Risk
		want bool
	}{
		{RoleAdmin, tool.RiskRead, true},
		{RoleAdmin, tool.RiskWrite, true},
		{RoleAdmin, tool.RiskDestructive, true},
		{RoleOperator, tool.RiskRead, true},
		{RoleOperator, tool.RiskWrite, true},
		{RoleOperator, tool.RiskDestructive, false},
		{RoleViewer, tool.RiskRead, true},
		{RoleViewer, tool.RiskWrite, false},
		{RoleViewer, tool.RiskDestructive, false},
		// The empty role is the trusted in-process principal (AI loop).
		{"", tool.RiskDestructive, true},
		{"root", tool.RiskRead, false},
	}
	for _, tt := range tests {
		if got := Can(tt.role, tt.risk); got != tt.want {
			t.Fatalf("Can(%q, %s) = %v, want %v", tt.role, tt.risk, got, tt.want)
		}
	}
}

func TestAllowDestructiveScope(t *testing.T) {
	if AllowsDestructive(nil) {
		t.Fatal("nil scopes must not allow destructive")
	}
	if !AllowsDestructive([]string{ScopeDestructive}) {
		t.Fatal("destructive scope must allow")
	}
	if AllowsDestructive([]string{"read"}) {
		t.Fatal("an unknown/reserved scope must not allow destructive")
	}
}

// TestCanToolRootModules pins the H-1 gate: files.* and site.* are root
// surfaces, so no browser-side role except admin may reach them at any risk
// class, while ordinary modules keep their operator/viewer policy.
func TestCanToolRootModules(t *testing.T) {
	tests := []struct {
		name   string
		role   string
		module string
		risk   tool.Risk
		want   bool
	}{
		{"viewer files read", RoleViewer, "files", tool.RiskRead, false},
		{"viewer files extract", RoleViewer, "files", tool.RiskWrite, false},
		{"operator files read", RoleOperator, "files", tool.RiskRead, false},
		{"operator files extract", RoleOperator, "files", tool.RiskWrite, false},
		{"operator site create", RoleOperator, "site", tool.RiskWrite, false},
		{"viewer site preview", RoleViewer, "site", tool.RiskRead, false},
		{"admin files read", RoleAdmin, "files", tool.RiskRead, true},
		{"admin site create", RoleAdmin, "site", tool.RiskWrite, true},
		// The empty role is the trusted in-process principal (AI loop).
		{"internal files write", "", "files", tool.RiskWrite, true},
		// Ordinary modules are unchanged.
		{"operator redis read", RoleOperator, "redis", tool.RiskRead, true},
		{"operator redis write", RoleOperator, "redis", tool.RiskWrite, true},
		{"viewer redis write", RoleViewer, "redis", tool.RiskWrite, false},
		{"operator terminal read", RoleOperator, "terminal", tool.RiskRead, true},
		{"operator terminal write", RoleOperator, "terminal", tool.RiskWrite, false},
		{"unknown role files read", "root", "files", tool.RiskRead, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CanTool(tt.role, tt.module, tt.risk); got != tt.want {
				t.Fatalf("CanTool(%q, %q, %s) = %v, want %v", tt.role, tt.module, tt.risk, got, tt.want)
			}
		})
	}
}
