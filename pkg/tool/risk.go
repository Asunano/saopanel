// Package tool defines the tool descriptor shared by modules, the registry and
// the AI layer: name, risk class, JSON schema, and the argv builder.
//
// Tools produce argv []string only — never a shell string (red line 1).
// M0-1 defines the risk vocabulary; the full descriptor lands in M0-2.
package tool

// Risk is the approval class of a tool call (01 §7.2).
type Risk uint8

const (
	// RiskRead needs no approval; reading is free but still allowlisted.
	RiskRead Risk = iota
	// RiskWrite requires human approval before execution.
	RiskWrite
	// RiskDestructive requires approval plus typing the target name, with a
	// 10 minute expiry.
	RiskDestructive
)

func (r Risk) String() string {
	switch r {
	case RiskRead:
		return "read"
	case RiskWrite:
		return "write"
	case RiskDestructive:
		return "destructive"
	default:
		return "unknown"
	}
}

// NeedsApproval reports whether the risk class gates execution.
func (r Risk) NeedsApproval() bool { return r >= RiskWrite }
