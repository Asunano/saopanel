package invoke

// Second half of a module's resource declaration (01 §7.3): the projection
// tells the model where a tool may work, and this check holds the call to the
// same place. Without it the declaration would be advice: the AI could still
// ask for /etc/shadow, policy would deny it, and the model would learn nothing
// about its own reach.
//
// Only the argument keys a tool declares as PathParams are checked. Scanning
// the whole argument tree looked simpler but is wrong in both directions: a
// regex such as "/error/" in logs.query would be refused as an escape, while a
// path hidden under an undeclared key would slip through. A declaration per
// tool is one line and states the truth.

import (
	"encoding/json"
	"sort"

	"saopanel/internal/core/policy"
	"saopanel/pkg/tool"
)

// CodeOutsideToolRoots is returned when a declared path argument points outside
// every root the owning module declared.
const CodeOutsideToolRoots = "outside_tool_roots"

// RootExpander resolves a module's declared roots into absolute paths
// (policy.Policy implements it).
type RootExpander interface {
	ExpandRoots(spec []string) ([]string, error)
}

// checkToolRoots enforces the declaration. A module that declares nothing is
// skipped: its tools are then either read-only or invisible to the AI.
func (d *Dispatcher) checkToolRoots(module string, t tool.Tool, args json.RawMessage) (string, string) {
	if len(t.PathParams) == 0 {
		return "", ""
	}
	declared := d.reg.Resources(module).Roots
	if len(declared) == 0 {
		// A tool that names path arguments but whose module declares no roots
		// cannot be checked at all, so it is refused rather than trusted.
		return CodeInternal, "tool " + t.Name + " declares path parameters but module " + module + " declares no roots"
	}
	if d.roots == nil {
		return CodeInternal, "module " + module + " declares roots but no root expander is wired"
	}
	roots, err := d.roots.ExpandRoots(declared)
	if err != nil {
		return CodeInternal, err.Error()
	}
	for _, p := range pathArgs(t, args) {
		if !withinAny(p, roots) {
			return CodeOutsideToolRoots, p + " is outside the roots declared by module " + module
		}
	}
	return "", ""
}

// pathArgs extracts the declared path arguments, in declaration order.
func pathArgs(t tool.Tool, args json.RawMessage) []string {
	if len(args) == 0 {
		return nil
	}
	var all map[string]any
	if err := json.Unmarshal(args, &all); err != nil {
		return nil // a body that does not parse is args_invalid, checked earlier
	}
	out := make([]string, 0, len(t.PathParams))
	for _, key := range t.PathParams {
		s, ok := all[key].(string)
		if !ok || s == "" {
			continue
		}
		out = append(out, s)
	}
	return out
}

// withinAny reports whether p lives under one of roots.
func withinAny(p string, roots []string) bool {
	for _, root := range roots {
		if policy.WithinRoot(p, root) {
			return true
		}
	}
	return false
}

// PathParamsOf lists the declared path keys of a tool, for diagnostics.
func PathParamsOf(t tool.Tool) []string {
	out := append([]string{}, t.PathParams...)
	sort.Strings(out)
	return out
}
