package invoke

// Second half of a module's resource declaration (01 §7.3): the projection
// tells the model where a tool may work, and this check holds the call to the
// same place. Without it the declaration would be advice: the AI could still
// ask for /etc/shadow, policy would deny it, and the model would learn nothing
// about its own reach.
//
// The check is deliberately blunt — every absolute path in the arguments must
// live under a declared root. Not per-parameter metadata: a per-parameter map
// is one more thing to forget when a tool is added, and forgetting it fails
// open.

import (
	"encoding/json"
	"sort"
	"strings"

	"saopanel/internal/core/policy"
)

// CodeOutsideToolRoots is returned when an argument points outside every root
// the owning module declared.
const CodeOutsideToolRoots = "outside_tool_roots"

// RootExpander resolves a module's declared roots into absolute paths
// (policy.Policy implements it).
type RootExpander interface {
	ExpandRoots(spec []string) ([]string, error)
}

// checkToolRoots enforces the declaration. A module that declares nothing is
// skipped: its own tools are then either read-only or invisible to the AI.
func (d *Dispatcher) checkToolRoots(module string, args json.RawMessage) (string, string) {
	declared := d.reg.Resources(module).Roots
	if len(declared) == 0 {
		return "", ""
	}
	if d.roots == nil {
		// A declaration without a policy is a wiring bug: refusing is the only
		// honest answer, because allowing would bypass the check entirely.
		return CodeInternal, "module " + module + " declares roots but no root expander is wired"
	}
	roots, err := d.roots.ExpandRoots(declared)
	if err != nil {
		return CodeInternal, err.Error()
	}
	for _, p := range absolutePaths(args) {
		if !withinAny(p, roots) {
			return CodeOutsideToolRoots, p + " is outside the roots declared by module " + module
		}
	}
	return "", ""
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

// absolutePaths collects every absolute-path string in the argument tree, in a
// stable order so an error message does not depend on map iteration.
func absolutePaths(args json.RawMessage) []string {
	if len(args) == 0 {
		return nil
	}
	var v any
	if err := json.Unmarshal(args, &v); err != nil {
		return nil // a body that does not parse is args_invalid, checked earlier
	}
	var out []string
	collectPaths(v, &out)
	sort.Strings(out)
	return out
}

func collectPaths(v any, out *[]string) {
	switch x := v.(type) {
	case string:
		if strings.HasPrefix(x, "/") {
			*out = append(*out, x)
		}
	case []any:
		for _, item := range x {
			collectPaths(item, out)
		}
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			collectPaths(x[k], out)
		}
	}
}
