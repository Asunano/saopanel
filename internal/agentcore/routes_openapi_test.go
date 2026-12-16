package agentcore

// P5d-2: the OpenAPI projection of the route manifest. Kept out of
// routes_manifest.go so both files stay inside the architecture line budget:
// the manifest owns the data and its invariants, this file owns the YAML text
// that docs/design/agent-api.openapi.yaml is generated from.

import (
	"errors"
	"strings"
)

// specDomainDescriptions is the OpenAPI tag text, keyed by domain. A domain
// without an entry still gets a tag named after it.
var specDomainDescriptions = map[string]string{
	"system":    "Health, capabilities, inventory, services and processes.",
	"sites":     "Sites, versions, certificates, backups, trash, database bindings.",
	"apps":      "Installed applications, the installable catalogue and the signed index.",
	"jobs":      "Persistent long-running jobs.",
	"files":     "File browser, content, transfer and trash.",
	"logs":      "Log sources, tail, stream, analytics and the audit chain.",
	"terminal":  "One-time ticket and WebSocket PTY.",
	"docker":    "Docker engine, containers, images, networks, volumes and compose.",
	"redis":     "Redis status, keys and backups.",
	"security":  "Host firewall changes and SSH hardening.",
	"firewall":  "Host firewall inventory and managed rule writes across UFW, iptables, firewalld and nftables.",
	"cron":      "Scheduled tasks and run history.",
	"databases": "Database servers, schemas, accounts, grants and backups.",
}

// specErrorResponses is the shared failure set, in status order.
var specErrorResponses = []struct{ code, ref string }{
	{"400", "BadRequest"}, {"401", "Unauthorized"}, {"403", "Forbidden"},
	{"404", "NotFound"}, {"409", "Conflict"}, {"422", "UnprocessableEntity"},
	{"500", "InternalError"}, {"503", "Unavailable"},
}

// renderSpec replaces the paths block and the tags: block; every other byte of
// the document is kept. A previous x-planned-paths block is dropped: the
// manifest is the only list of operations the contract may promise.
func renderSpec(src []byte, routes []Route) ([]byte, error) {
	lines := strings.Split(string(src), "\n")
	start := -1
	for i, line := range lines {
		if line == "paths:" {
			start = i
			break
		}
	}
	if start < 0 {
		return nil, errors.New("openapi: no top-level paths: key")
	}
	end := start + 1
	for end < len(lines) && (lines[end] == "" || strings.HasPrefix(lines[end], " ")) {
		end++
	}
	out := ensureSpecTags(lines[:start])
	out = append(out, "paths:")
	out = append(out, specPathLines(routes)...)
	return []byte(strings.Join(append(out, dropSpecBlock(lines[end:], "x-planned-paths:")...), "\n")), nil
}

// dropSpecBlock removes a top-level key and its indented block.
func dropSpecBlock(lines []string, key string) []string {
	for i, line := range lines {
		if line != key {
			continue
		}
		j := i + 1
		for j < len(lines) && (lines[j] == "" || strings.HasPrefix(lines[j], " ")) {
			j++
		}
		return append(append([]string{}, lines[:i]...), lines[j:]...)
	}
	return lines
}

// ensureSpecTags appends a tag for every domain the root tags: list lacks.
func ensureSpecTags(head []string) []string {
	start := -1
	for i, line := range head {
		if line == "tags:" {
			start = i
			break
		}
	}
	if start < 0 {
		return head
	}
	end := start + 1
	for end < len(head) && (head[end] == "" || strings.HasPrefix(head[end], " ")) {
		end++
	}
	have := map[string]bool{}
	for _, line := range head[start+1 : end] {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "- name: "); ok {
			have[name] = true
		}
	}
	var add []string
	for _, domain := range specDomains(AgentRoutes()) {
		if have[domain] {
			continue
		}
		desc := specDomainDescriptions[domain]
		if desc == "" {
			desc = domain
		}
		add = append(add, "  - name: "+domain, "    description: "+yamlQuote(desc))
	}
	insert := end
	for insert > start+1 && head[insert-1] == "" {
		insert--
	}
	out := append([]string{}, head[:insert]...)
	out = append(out, add...)
	return append(out, head[insert:]...)
}

func specDomains(routes []Route) []string {
	var out []string
	seen := map[string]bool{}
	for _, r := range routes {
		if !seen[r.Domain] {
			seen[r.Domain] = true
			out = append(out, r.Domain)
		}
	}
	return out
}

// specPathLines renders the paths mapping, grouped by pattern in manifest order.
func specPathLines(routes []Route) []string {
	var order []string
	grouped := map[string][]Route{}
	for _, r := range routes {
		pattern := strings.TrimPrefix(r.Pattern, "/v1")
		if _, ok := grouped[pattern]; !ok {
			order = append(order, pattern)
		}
		grouped[pattern] = append(grouped[pattern], r)
	}
	var out []string
	for _, pattern := range order {
		out = append(out, "  "+pattern+":")
		for _, r := range grouped[pattern] {
			out = append(out, synthOperation(r)...)
		}
	}
	return out
}

// synthOperation renders one manifest route as an OpenAPI operation.
func synthOperation(r Route) []string {
	out := []string{
		"    " + strings.ToLower(r.Method) + ":",
		"      tags: [" + r.Domain + "]",
		"      operationId: " + routeOperationID(r),
		"      summary: " + yamlQuote(r.Summary),
	}
	out = append(out, synthSecurity(r)...)
	out = append(out, "      parameters:")
	out = append(out, synthParameters(r)...)
	out = append(out, synthRequestBody(r)...)
	out = append(out, synthResponses(r)...)
	return append(out, synthMeta(r)...)
}

func synthSecurity(r Route) []string {
	if r.Auth == AuthTicket {
		return []string{"      security: []"}
	}
	return []string{"      security:", "        - bearerAuth: []"}
}

func synthParameters(r Route) []string {
	out := []string{"        - $ref: '#/components/parameters/RequestId'"}
	if r.Write {
		out = append(out, "        - $ref: '#/components/parameters/IdempotencyKeyOptional'")
	}
	if r.Approval != "" {
		out = append(out, "        - $ref: '#/components/parameters/ApprovalTokenRequired'")
	}
	if r.Auth == AuthTicket {
		out = append(out, "        - name: ticket", "          in: query", "          required: true",
			"          schema: { type: string }")
	}
	for _, p := range RoutePathParams(r.Pattern) {
		out = append(out, "        - name: "+p, "          in: path", "          required: true",
			"          schema: { type: string }")
	}
	return out
}

func synthRequestBody(r Route) []string {
	if !r.Write || r.Method == "DELETE" {
		return nil
	}
	// An exempt write may or may not carry a body (cancel/undo take none), so
	// the generated contract under-constrains instead of promising one.
	required := "true"
	if r.Approval == "" {
		required = "false"
	}
	return []string{"      requestBody:", "        required: " + required, "        content:",
		"          application/json:", "            schema:", "              type: object"}
}

func synthResponses(r Route) []string {
	out := []string{"      responses:"}
	switch r.Media {
	case MediaBinary:
		out = append(out, "        '200':", "          description: File content",
			"          content:", "            application/octet-stream:",
			"              schema: { type: string, format: binary }")
	case MediaSSE:
		out = append(out, "        '200':", "          description: Event stream",
			"          content:", "            text/event-stream:",
			"              schema: { type: string }")
	case MediaWS:
		out = append(out, "        '101':", "          description: Switching Protocols",
			"        '426':", "          description: Upgrade Required")
	default:
		out = append(out, "        '200':", "          description: Success", "          content:",
			"            application/json:", "              schema:",
			"                $ref: '#/components/schemas/Envelope'")
	}
	for _, e := range specErrorResponses {
		if !r.Write && (e.code == "400" || e.code == "409" || e.code == "422") {
			continue
		}
		out = append(out, "        '"+e.code+"':", "          $ref: '#/components/responses/"+e.ref+"'")
	}
	return out
}

func synthMeta(r Route) []string {
	kind := "read"
	if r.Write {
		kind = "write"
	}
	out := []string{"      x-saopanel:", "        kind: " + kind, "        risk: " + routeRisk(r)}
	if r.Media != MediaJSON {
		out = append(out, "        media: "+string(r.Media))
	}
	if r.Auth == AuthTicket {
		out = append(out, "        auth: ticket")
	}
	if r.Approval != "" {
		out = append(out, "        approval: required", "        approval_tool: "+r.Approval)
	} else {
		out = append(out, "        approval: not-required")
		if r.Exempt != "" {
			out = append(out, "        approval_reason: "+r.Exempt)
		}
	}
	return append(out, "        scope: "+r.Scope)
}

// routeRisk is the §4.6 risk class: the tool's class for an approved write,
// plain write for an exemption, read otherwise. A comma-separated tool list
// takes the highest class it names.
func routeRisk(r Route) string {
	if !r.Write {
		return "read"
	}
	for _, tool := range strings.Split(r.Approval, ",") {
		if tool != "" && toolRisk(tool) == apiApprovalRiskDestructive {
			return apiApprovalRiskDestructive
		}
	}
	return apiApprovalRiskWrite
}

// routeOperationID derives a unique operationId from method and pattern.
func routeOperationID(r Route) string {
	var b strings.Builder
	b.WriteString(strings.ToLower(r.Method))
	for _, seg := range strings.Split(strings.TrimPrefix(r.Pattern, "/v1/"), "/") {
		if seg == "" {
			continue
		}
		if strings.HasPrefix(seg, "{") {
			b.WriteString("By" + titleWord(strings.Trim(seg, "{}")))
			continue
		}
		b.WriteString(titleWord(seg))
	}
	return b.String()
}

func titleWord(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// isSpecMethod reports whether a trimmed line starts an operation object.
func isSpecMethod(trimmed string) bool {
	switch strings.TrimSuffix(trimmed, ":") {
	case "get", "put", "post", "delete", "options", "head", "patch", "trace":
		return strings.HasSuffix(trimmed, ":")
	}
	return false
}

func yamlQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
