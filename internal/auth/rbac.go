package auth

// Role and scope policy. The schema always had a role column; v1.x upgrades it
// from "reserved" to enforced. Every gate (invoke risk, approval, user
// management) calls these helpers so there is one answer to "may this role do
// that?".

import "saopanel/pkg/tool"

const (
	// RoleAdmin owns the panel: user management, settings, destructive tools.
	RoleAdmin = "admin"
	// RoleOperator can read and run ordinary writes, but not destructive or
	// system-critical operations.
	RoleOperator = "operator"
	// RoleViewer is read-only.
	RoleViewer = "viewer"

	// ScopeDestructive lets an admin-owned API key run destructive tools. A
	// key without it is denied even when its role is admin.
	ScopeDestructive = "destructive"
)

// IsAdmin is the single spelling of the admin check. Modules that used
// role == "admin" should call this instead.
func IsAdmin(role string) bool { return role == RoleAdmin }

// ValidRole reports whether role is one of the known principals.
func ValidRole(role string) bool {
	switch role {
	case RoleAdmin, RoleOperator, RoleViewer:
		return true
	default:
		return false
	}
}

// Can reports whether role may call a tool of the given risk.
//
// The empty role is the trusted in-process principal (the AI loop and panel
// subsystem): it keeps full capability because it is not a browser or a script
// credential and never crosses the HTTP boundary with an attacker-controlled
// role. Unknown roles fail closed.
func Can(role string, risk tool.Risk) bool {
	switch role {
	case "", RoleAdmin:
		return true
	case RoleOperator:
		return risk <= tool.RiskWrite
	case RoleViewer:
		return risk == tool.RiskRead
	default:
		return false
	}
}

// systemCriticalModules may be read by an operator but not written. The tool
// risk class alone is not enough: a cron.create is "write" yet it creates a
// shell task, and an appstore install writes the host. These modules stay
// admin-only on their write surface until they grow a finer permission model.
var systemCriticalModules = map[string]struct{}{
	"appstore": {},
	"cron":     {},
	"database": {},
	"docker":   {},
	"security": {},
	"settings": {},
	"system":   {},
	"terminal": {},
}

// rootModules own root-capable tools: the P9-5 full-disk file manager
// (files.*) and site provisioning (site.*). The agent runs the file tools with
// FullRoot, so a files.read is a read of /etc/shadow or state/secrets and a
// site.create writes the host; the risk class alone cannot express that. Every
// risk level of these modules is administrator-only, on every entry
// (/api/invoke, /api/nodes/{id}/invoke and /mcp), until a tool grows a
// narrower path grant of its own.
var rootModules = map[string]struct{}{
	"files": {},
	"site":  {},
}

// CanTool adds the module-level policy on top of the risk class. Operator
// keeps ordinary writes (redis, monitor, logs) but not the root modules above
// nor the system-critical ones: an operator (and, for root modules, a viewer)
// must not inherit the agent's root capability through invoke or MCP.
func CanTool(role, module string, risk tool.Risk) bool {
	if !Can(role, risk) {
		return false
	}
	if role == "" || role == RoleAdmin {
		return true
	}
	if _, root := rootModules[module]; root {
		return false
	}
	if _, critical := systemCriticalModules[module]; critical {
		return risk == tool.RiskRead
	}
	return true
}

// AllowsDestructive reports whether an API key carries the destructive scope.
// Session users are gated by role alone; scopes exist for scripts.
func AllowsDestructive(scopes []string) bool {
	for _, s := range scopes {
		if s == ScopeDestructive {
			return true
		}
	}
	return false
}
