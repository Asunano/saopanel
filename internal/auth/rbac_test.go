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
