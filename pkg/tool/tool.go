// Package tool defines the tool descriptor shared by modules, the registry and
// the AI layer: name, risk class, JSON schema, argv builder and in-process call.
//
// Tools produce argv []string only — never a shell string (red line 1).
package tool

import (
	"context"
	"encoding/json"
	"time"
)

// Tool is the unit of capability a module exposes (01 §2.2).
//
// Exactly one of Build/Call is normally set: Build → the agent runs the argv
// locally; Call → the panel answers in-process. Both must return structured
// data, never a bare log string.
type Tool struct {
	Name       string // "<module>.<verb>", e.g. "system.info"
	Title      string
	Desc       string
	Risk       Risk
	Idempotent bool
	// NoGrant marks a tool a plan grant never covers, even at RiskWrite:
	// every call still needs its own per-call approval (e.g. cmd.run).
	// It is an extra per-call restriction beyond RiskDestructive.
	NoGrant  bool
	Timeout  time.Duration
	Schema   json.RawMessage
	Validate func(json.RawMessage) error
	// PathParams names the argument keys that hold a filesystem path. invoke
	// checks these against the owning module's declared roots, so the check
	// scans declared keys only: a regex, a source id or a since-expression is
	// not mistaken for a path (01 §7.3). A key may be a top-level path
	// ("path"), an array of paths ("paths"), or a nested array-object token
	// such as "items[].path" that reads path from each object in items.
	PathParams []string
	Build      func(json.RawMessage) ([]string, error)
	Call       func(context.Context, json.RawMessage) (any, error)
}

// Resources is what a module declares it needs. Anything not declared is not
// usable — the allowlist is positive (01 §7.5).
type Resources struct {
	Binaries   []string // absolute paths, e.g. "/usr/sbin/nginx"
	Roots      []string // directory roots it may touch
	Units      []string // systemd units it may operate
	Containers []string // container names (prefix match)
	Egress     []string // external hosts it may reach
}

// Empty reports whether the declaration grants nothing.
func (r Resources) Empty() bool {
	return len(r.Binaries) == 0 && len(r.Roots) == 0 &&
		len(r.Units) == 0 && len(r.Containers) == 0 && len(r.Egress) == 0
}
