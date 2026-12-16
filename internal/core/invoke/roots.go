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
	"strings"
	"unicode/utf8"

	"saopanel/internal/core/policy"
	"saopanel/pkg/tool"
)

// CodeOutsideToolRoots is returned when a declared path argument points outside
// every root the owning module declared.
const CodeOutsideToolRoots = "outside_tool_roots"

const (
	// maxListedRoots is how many allowed roots a refusal names before an
	// ellipsis; the model only needs the shape of the allowed ring.
	maxListedRoots = 6
	// maxRootsMessageBytes bounds the whole refusal so one long argument cannot
	// crowd the model's context. It leaves room for the loop's
	// "outside_tool_roots: " code prefix, keeping the rendered error ≤ 400 B.
	maxRootsMessageBytes = 380
	maxRefusalPathBytes  = 160
	maxRefusalScopeBytes = 80
)

// OutsideRootsMessage is the shared outside_tool_roots wording for invoke and
// the AI loop: it names the offending path, the declaring scope and a bounded
// list of allowed roots so the model can correct itself instead of guessing.
func OutsideRootsMessage(path, scope string, roots []string) string {
	head := clipRunes(path, maxRefusalPathBytes) + " is outside " +
		clipRunes(scope, maxRefusalScopeBytes) + " (allowed: "
	tail := ")"
	room := maxRootsMessageBytes - len(head) - len(tail)
	if room < 0 {
		room = 0
	}
	msg := head + rootsSummary(roots, maxListedRoots, room) + tail
	if len(msg) > maxRootsMessageBytes {
		msg = clipRunes(msg, maxRootsMessageBytes)
	}
	return msg
}

// rootsSummary lists at most max roots within budget bytes. More roots (or a
// list over budget) end with … so the model knows the list is not exhaustive.
func rootsSummary(roots []string, max, budget int) string {
	if budget <= 0 {
		return ""
	}
	uniq := make([]string, 0, len(roots))
	seen := make(map[string]bool, len(roots))
	for _, root := range roots {
		if root == "" || seen[root] {
			continue
		}
		seen[root] = true
		uniq = append(uniq, root)
	}
	if len(uniq) == 0 {
		return ""
	}
	truncated := len(uniq) > max
	if truncated {
		uniq = uniq[:max]
	}
	out := strings.Join(uniq, ", ")
	if truncated {
		out += ", …"
	}
	if len(out) > budget {
		out = clipRunes(out, budget)
	}
	return out
}

// clipRunes truncates s to at most max bytes on a rune boundary, marking a cut
// with an ellipsis (or cutting cleanly when max cannot hold one).
func clipRunes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	if max <= 0 {
		return ""
	}
	const mark = "…"
	if max < len(mark) {
		cut := max
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		return s[:cut]
	}
	cut := max - len(mark)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + mark
}

// RootExpander resolves a module's declared roots into absolute paths
// (policy.Policy implements it).
type RootExpander interface {
	ExpandRoots(spec []string) ([]string, error)
}

// checkToolRoots enforces the declaration. A module that declares nothing is
// skipped: its tools are then either read-only or invisible to the AI.
func (d *Dispatcher) checkToolRoots(module string, t tool.Tool, req Request) (string, string) {
	if len(t.PathParams) == 0 {
		return "", ""
	}
	var roots []string
	if len(req.AllowRoots) > 0 {
		// The caller (the AI loop in full mode) replaces the module declaration
		// for this one call; the agent's own policy is still the final gate.
		roots = req.AllowRoots
	} else {
		declared := d.reg.Resources(module).Roots
		if len(declared) == 0 {
			// A tool that names path arguments but whose module declares no roots
			// cannot be checked at all, so it is refused rather than trusted.
			return CodeInternal, "tool " + t.Name + " declares path parameters but module " + module + " declares no roots"
		}
		if d.roots == nil {
			return CodeInternal, "module " + module + " declares roots but no root expander is wired"
		}
		var err error
		roots, err = d.roots.ExpandRoots(declared)
		if err != nil {
			return CodeInternal, err.Error()
		}
	}
	for _, p := range PathArgs(t, req.Args) {
		if !withinAny(p, roots) {
			if len(req.AllowRoots) > 0 {
				return CodeOutsideToolRoots,
					OutsideRootsMessage(p, "the allowed roots for this call", roots)
			}
			return CodeOutsideToolRoots, OutsideRootsMessage(p, module+"'s declared roots", roots)
		}
	}
	return "", ""
}

// PathArgs extracts a tool's declared path arguments, in declaration order. A
// declared key may hold one path, a list of them (files.archive packs many),
// or a nested array-object token such as "items[].path" (files.rename.batch
// renames many entries); list items keep their order and empty entries are
// skipped.
//
// It is exported because the AI loop pre-checks the same declaration before a
// call is announced: both sides must read the arguments the same way, or a call
// the dispatcher would refuse reaches an approval card first.
func PathArgs(t tool.Tool, args json.RawMessage) []string {
	if len(args) == 0 {
		return nil
	}
	var all map[string]any
	if err := json.Unmarshal(args, &all); err != nil {
		return nil // a body that does not parse is args_invalid, checked earlier
	}
	out := make([]string, 0, len(t.PathParams))
	for _, key := range t.PathParams {
		if strings.Contains(key, "[]") {
			out = appendArrayPaths(out, all, key)
			continue
		}
		out = appendPathValue(out, all[key])
	}
	return out
}

// appendArrayPaths resolves a token that walks arrays: "items[].path" reads
// path from each object in items, "items[]" reads the string items themselves,
// and further [] or dotted segments are followed recursively. Any other shape
// is not a path and is left to the tool's own validation.
func appendArrayPaths(out []string, v any, token string) []string {
	i := strings.Index(token, "[]")
	if i < 0 {
		return appendDottedPath(out, v, token)
	}
	if field := token[:i]; field != "" {
		obj, ok := v.(map[string]any)
		if !ok {
			return out
		}
		v = obj[field]
	}
	arr, ok := v.([]any)
	if !ok {
		return out
	}
	rest := strings.TrimPrefix(token[i+2:], ".")
	for _, item := range arr {
		switch {
		case rest == "":
			out = appendPathValue(out, item)
		case strings.Contains(rest, "[]"):
			out = appendArrayPaths(out, item, rest)
		default:
			out = appendDottedPath(out, item, rest)
		}
	}
	return out
}

// appendDottedPath walks object fields by "." segments and appends the leaf.
func appendDottedPath(out []string, v any, path string) []string {
	for _, part := range strings.Split(path, ".") {
		obj, ok := v.(map[string]any)
		if !ok {
			return out
		}
		v = obj[part]
	}
	return appendPathValue(out, v)
}

// appendPathValue appends one argument value's paths: a string, or the string
// items of an array. Any other shape is not a path and is left to the tool's
// own validation.
func appendPathValue(out []string, v any) []string {
	switch v := v.(type) {
	case string:
		if v != "" {
			out = append(out, v)
		}
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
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
