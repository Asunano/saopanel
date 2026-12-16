package agentcore

// Route-manifest validation and path-parameter helpers. Split from
// routes_manifest.go when the chunked-upload routes pushed the table over the
// 400-line architecture budget; the table stays the single source of truth.

import (
	"fmt"
	"strings"
)

// validateRoutes reports every invariant break; an empty result means the
// table is well formed. It is called by the tests and by the generator.
func validateRoutes(routes []Route) []string {
	var out []string
	seen := map[string]bool{}
	for _, r := range routes {
		key := r.Method + " " + r.Pattern
		if seen[key] {
			out = append(out, "duplicate route "+key)
		}
		seen[key] = true
		if !routeMethods[r.Method] {
			out = append(out, fmt.Sprintf("%s: unsupported method %q", key, r.Method))
		}
		if !strings.HasPrefix(r.Pattern, "/v1/") || strings.HasSuffix(r.Pattern, "/") {
			out = append(out, key+": pattern must be an absolute /v1/ path without a trailing slash")
		}
		if err := checkRoutePattern(r.Pattern); err != nil {
			out = append(out, key+": "+err.Error())
		}
		if r.Domain == "" || r.Summary == "" {
			out = append(out, key+": domain and summary are required")
		}
		wantScope := r.Domain + ":read"
		if r.Write {
			wantScope = r.Domain + ":write"
		}
		if r.Scope != wantScope {
			out = append(out, fmt.Sprintf("%s: scope %q, want %q", key, r.Scope, wantScope))
		}
		if r.Auth != AuthBearer && r.Auth != AuthTicket {
			out = append(out, key+": auth must be bearer or ticket")
		}
		if r.Media != MediaJSON && r.Media != MediaBinary && r.Media != MediaSSE && r.Media != MediaWS {
			out = append(out, key+": unknown media kind")
		}
		out = append(out, checkRoutePolicy(r)...)
	}
	return out
}

// checkRoutePolicy pins the approval/scope marker rule: a write names exactly
// one of an approval tool or an exemption reason; a read names neither.
func checkRoutePolicy(r Route) []string {
	key := r.Method + " " + r.Pattern
	switch {
	case r.Write && (r.Approval == "") == (r.Exempt == ""):
		return []string{key + ": a write needs exactly one of approval or exemption"}
	case !r.Write && (r.Approval != "" || r.Exempt != ""):
		return []string{key + ": a read must not carry an approval or exemption"}
	}
	if r.Exempt != "" && r.Exempt != ExemptStopLoss && r.Exempt != ExemptDryRun &&
		r.Exempt != ExemptReadShaped && r.Exempt != ExemptUploadSession {
		return []string{key + ": unknown exemption " + r.Exempt}
	}
	for _, tool := range strings.Split(r.Approval, ",") {
		if tool != "" && !validApprovalTool(tool) {
			return []string{key + ": approval tool " + tool + " is not a dotted id"}
		}
	}
	return nil
}

// validApprovalTool accepts the dotted tool ids of api_approval_tools.go.
func validApprovalTool(tool string) bool {
	if strings.ContainsAny(tool, " \t/") {
		return false
	}
	parts := strings.Split(tool, ".")
	return len(parts) >= 2 && parts[0] != "" && parts[len(parts)-1] != ""
}

// checkRoutePattern rejects an unbalanced or empty placeholder.
func checkRoutePattern(pattern string) error {
	for _, seg := range strings.Split(pattern, "/") {
		if seg == "" {
			continue
		}
		if !strings.Contains(seg, "{") && !strings.Contains(seg, "}") {
			continue
		}
		if !strings.HasPrefix(seg, "{") || !strings.HasSuffix(seg, "}") ||
			strings.Count(seg, "{") != 1 || strings.Count(seg, "}") != 1 {
			return fmt.Errorf("segment %q is not a whole {placeholder}", seg)
		}
		name := strings.TrimSuffix(strings.TrimPrefix(seg, "{"), "}")
		if name == "" || strings.ContainsAny(name, "{} /") {
			return fmt.Errorf("placeholder %q is not a name", seg)
		}
	}
	return nil
}

// RoutePathParams returns the {placeholders} of a pattern in order.
func RoutePathParams(pattern string) []string {
	var out []string
	for _, seg := range strings.Split(pattern, "/") {
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			out = append(out, strings.TrimSuffix(strings.TrimPrefix(seg, "{"), "}"))
		}
	}
	return out
}
