package api

// P4a-9: the host security write surface — the firewall manager and SSH
// hardening. The read half is the generic agent read proxy (nodes_proxy.go)
// with "security" in agentReadKinds; this file owns the mutations, so a
// firewall plan, a scheduled change or an SSH apply can never turn into a
// buffered read.
//
// The agent checks the approval tool and risk class against its own route
// (agent-api §9.11), so the shapes here are exact: scheduling a firewall change
// spends security.firewall.apply (write) and applying SSH hardening spends
// security.ssh.harden (write). The firewall plan, the firewall undo and an SSH
// dry-run write nothing on the host, so the agent serves them without a token
// and the panel mints none: a token spent there is a token consumed for nothing.

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
)

const (
	// agentSecurityBase is the agent security domain root; the read proxy and
	// every mutation here share it.
	agentSecurityBase = "/v1/security"
	// agentSecurityFirewall is the inspect read (GET) behind firewall rules.
	agentSecurityFirewall = agentSecurityBase + "/firewall"
	// agentSecurityFirewallPlan is the dry-run that writes no state.
	agentSecurityFirewallPlan = agentSecurityFirewall + "/plan"
	// agentSecurityFirewallChanges is the schedule POST and the {id} reads.
	agentSecurityFirewallChanges = agentSecurityFirewall + "/changes"
	// agentSecuritySSH is the dry-run/apply POST; dry_run decides which.
	agentSecuritySSH = agentSecurityBase + "/ssh"

	// agentSecurityFirewallApplyTool and agentSecuritySSHHardenTool are the
	// approval ids the agent's route table names. The claims must repeat them
	// verbatim, and both routes are risk write: neither deletes a resource.
	agentSecurityFirewallApplyTool = "security.firewall.apply"
	agentSecuritySSHHardenTool     = "security.ssh.harden"
)

// agentJSONWrite is one allowed JSON POST mutation: the tool the signed
// approval names, the risk class the agent checks it against, and whether the
// route can run without a token. approval=false is a dry-run or stop-loss route
// (the firewall plan and undo); dryRunBody=true means the request body's
// dry_run decides per request (SSH hardening, nginx adoption).
type agentJSONWrite struct {
	tool, risk string
	approval   bool
	dryRunBody bool
	// timeout overrides the 5s proxy default for a call that may run many
	// fixed host commands (firewall expansion). Zero keeps the default.
	timeout time.Duration
	// normalize edits the browser body before it is hashed and forwarded. It is
	// used to add the panel/SSH guard ports an enable request must carry.
	normalize func([]byte, string) ([]byte, error)
}

// agentSecurityWriteRoutes is the exact write surface: the one method each
// agent path accepts and the approval that route spends. The undo route is
// dynamic and built by agentSecurityUndoPath.
var agentSecurityWriteRoutes = map[string]agentJSONWrite{
	agentSecurityFirewallPlan:    {},
	agentSecurityFirewallChanges: {tool: agentSecurityFirewallApplyTool, risk: bff.ApprovalRiskWrite, approval: true},
	agentSecuritySSH: {
		tool: agentSecuritySSHHardenTool, risk: bff.ApprovalRiskWrite,
		approval: true, dryRunBody: true,
	},
}

// handleAgentSecurityWrite proxies one security mutation: the exact
// method/path allowlist is checked here and the shared proxy does the rest.
// The plan, undo and dry-run routes are behind the same gate: they belong to
// the administrator-only security workflow, and dry_run lives in the body, so
// the role check must come before the body is read.
func (o Options) handleAgentSecurityWrite(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	agentPath, route, ok := agentSecurityWritePath(r)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only the documented security write endpoints are proxied")
		return
	}
	o.proxyAgentJSONWrite(w, r, agentPath, route)
}

// proxyAgentJSONWrite proxies one resolved JSON write: node resolution and
// failure mapping are the read proxy's, plus a bounded body and the approval the
// route spends (none for a plan, an undo or a dry-run).
func (o Options) proxyAgentJSONWrite(w http.ResponseWriter, r *http.Request,
	agentPath string, route agentJSONWrite) {
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	body, ok := readAgentWriteBody(w, r)
	if !ok {
		return
	}
	// The firewall plan and schedule routes are the two the agent decodes with a
	// closed shape: rule.id and a non-empty guard_ports are mandatory there, and
	// the browser's confirm/plan_token must not reach the strict decoder. The
	// same normalized bytes feed the approval hash, so the token binds exactly
	// what the agent validates.
	if agentPath == agentSecurityFirewallPlan || agentPath == agentSecurityFirewallChanges {
		var err error
		body, err = normalizeFirewallWriteBody(body, o.PanelListen)
		if err != nil {
			writeAgentNormalizeError(w, err)
			return
		}
	}
	if route.normalize != nil {
		var err error
		body, err = route.normalize(body, o.PanelListen)
		if err != nil {
			writeAgentNormalizeError(w, err)
			return
		}
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method:    r.Method,
		NodeID:    id,
		Path:      agentPath,
		RawQuery:  r.URL.RawQuery,
		Header:    forwardAgentHeaders(r.Header, agentWriteHeaders),
		BodyBytes: body,
		Timeout:   route.timeout,
		Approval:  agentJSONWriteApproval(r, id, route, body),
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

// errFirewallArgs marks a body the BFF cannot normalize. The caller answers
// 422 args_invalid, the same code the agent's strict decoder would use.
var errFirewallArgs = errors.New("firewall body is not a JSON rule object")

// maxFirewallGuardPorts mirrors the agent's cap; the default list can never
// reach it, but the contract is written down here too.
const maxFirewallGuardPorts = 8

// normalizeFirewallWriteBody turns either accepted browser shape into the
// closed shape the agent decodes for plan/schedule:
//
//	{a,proto,port,source}              (old flat form)
//	{rule:{...},guard_ports:[...]}     (already normalized)
//
// It fills rule.id with 16 lowercase hex when empty, fills guard_ports with the
// panel port plus 22/80/443 when empty, and drops confirm/plan_token: those are
// browser gates the agent's strict decoder rejects. When the body already is
// normalized the original bytes are returned unchanged, so the approval hash
// keeps binding exactly what the browser sent.
func normalizeFirewallWriteBody(body []byte, panelListen string) ([]byte, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, errFirewallArgs
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &top); err != nil || top == nil {
		return nil, errFirewallArgs
	}
	rule, rebuilt, err := firewallWriteRule(top)
	if err != nil {
		return nil, err
	}
	ports, defaulted, err := firewallWriteGuardPorts(top, panelListen)
	if err != nil {
		return nil, err
	}
	if !rebuilt && !defaulted {
		return body, nil
	}
	out, err := json.Marshal(struct {
		Rule       json.RawMessage `json:"rule"`
		GuardPorts []int           `json:"guard_ports"`
	}{Rule: rule, GuardPorts: ports})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// firewallWriteRule picks the rule from either shape, returns it as JSON and
// reports whether the top level must be rebuilt. A flat body's action/proto/
// port/source are consumed into rule; confirm/plan_token are dropped. A nested
// rule keeps its fields but gains an id when it has none.
func firewallWriteRule(top map[string]json.RawMessage) (json.RawMessage, bool, error) {
	rule := map[string]json.RawMessage{}
	raw, hasRule := top["rule"]
	nested := hasRule && !isJSONNull(raw)
	if nested {
		if err := json.Unmarshal(raw, &rule); err != nil || rule == nil {
			return nil, false, errFirewallArgs
		}
	}
	changed := !nested
	for _, key := range []string{"action", "proto", "port", "source"} {
		if value, ok := top[key]; ok {
			if !nested {
				rule[key] = value
			}
			changed = true
		}
	}
	for _, key := range []string{"confirm", "plan_token"} {
		if _, ok := top[key]; ok {
			changed = true
		}
	}
	var id string
	if rawID, ok := rule["id"]; ok {
		if err := json.Unmarshal(rawID, &id); err != nil {
			return nil, false, errFirewallArgs
		}
	}
	if strings.TrimSpace(id) == "" {
		fresh, err := newFirewallRuleID()
		if err != nil {
			return nil, false, err
		}
		encoded, _ := json.Marshal(fresh)
		rule["id"] = encoded
		changed = true
	}
	encoded, err := json.Marshal(rule)
	if err != nil {
		return nil, false, err
	}
	return encoded, changed, nil
}

// firewallWriteGuardPorts keeps an explicit non-empty list and replaces a
// missing, null or empty one with the panel's safety list. A wrong element type
// is the browser's error, not a reason to guess.
func firewallWriteGuardPorts(top map[string]json.RawMessage, panelListen string) ([]int, bool, error) {
	raw, ok := top["guard_ports"]
	if !ok || isJSONNull(raw) {
		return defaultFirewallGuardPorts(panelListen), true, nil
	}
	var ports []int
	if err := json.Unmarshal(raw, &ports); err != nil {
		return nil, false, errFirewallArgs
	}
	if len(ports) == 0 {
		return defaultFirewallGuardPorts(panelListen), true, nil
	}
	return ports, false, nil
}

// defaultFirewallGuardPorts is [panelPort,22,80,443] deduplicated, in range and
// capped. An unparsable PanelListen contributes no port: the panel cannot know
// where it listens, so it guards only the fixed SSH/HTTP(S) ports.
func defaultFirewallGuardPorts(panelListen string) []int {
	out := make([]int, 0, 4)
	seen := make(map[int]bool, 4)
	add := func(port int) {
		if port < 1 || port > 65535 || seen[port] || len(out) >= maxFirewallGuardPorts {
			return
		}
		seen[port] = true
		out = append(out, port)
	}
	add(firewallPanelPort(panelListen))
	add(22)
	add(80)
	add(443)
	return out
}

// firewallPanelPort extracts the numeric port from PanelListen. Zero means the
// value is not host:port, which is the documented fallback trigger.
func firewallPanelPort(panelListen string) int {
	_, portText, err := net.SplitHostPort(strings.TrimSpace(panelListen))
	if err != nil {
		return 0
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return 0
	}
	return port
}

// newFirewallRuleID is the panel's 16-lowercase-hex rule id.
func newFirewallRuleID() (string, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

// isJSONNull reports whether raw is the JSON literal null.
func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// agentSecurityWritePath rebuilds the agent path and checks the exact
// method/path pair, so a GET to /v1/security/ssh cannot become a write and a
// deeper path cannot become an approval for a different route.
func agentSecurityWritePath(r *http.Request) (string, agentJSONWrite, bool) {
	if r.Method != http.MethodPost {
		return "", agentJSONWrite{}, false
	}
	rest := chi.URLParam(r, "*")
	if rest == "" {
		return "", agentJSONWrite{}, false
	}
	agentPath := agentSecurityBase + "/" + rest
	if route, ok := agentSecurityWriteRoutes[agentPath]; ok {
		return agentPath, route, true
	}
	return agentSecurityUndoPath(rest, r.URL.RawPath != "")
}

// agentSecurityUndoPath rebuilds /v1/security/firewall/changes/{id}/undo. The
// change id is one segment, so a trailing slash, an empty or dot segment, an
// escaped slash and a deeper path name no change and answer 405 instead of
// minting anything.
func agentSecurityUndoPath(rest string, escaped bool) (string, agentJSONWrite, bool) {
	const prefix = "firewall/changes/"
	const suffix = "/undo"
	if !strings.HasPrefix(rest, prefix) || !strings.HasSuffix(rest, suffix) {
		return "", agentJSONWrite{}, false
	}
	segment := strings.TrimSuffix(strings.TrimPrefix(rest, prefix), suffix)
	changeID, ok := agentSecurityChangeID(segment, escaped)
	if !ok {
		return "", agentJSONWrite{}, false
	}
	return agentSecurityFirewallChanges + "/" + changeID + "/undo", agentJSONWrite{}, true
}

// agentSecurityChangeID decodes the one path segment naming a firewall change.
// chi hands back the escaped path when the request's RawPath is set (for
// example %2F) and the decoded path otherwise, so unescaping only in the first
// case decodes exactly once. A decoded slash means the request tried to name
// two segments, and a dot segment would let the agent walk a parent path; both
// are refused before the request is forwarded.
func agentSecurityChangeID(segment string, escaped bool) (string, bool) {
	id := segment
	if escaped {
		decoded, err := url.PathUnescape(segment)
		if err != nil {
			return "", false
		}
		id = decoded
	}
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\") {
		return "", false
	}
	return id, true
}

// agentJSONWriteApproval is the approval one JSON write spends, or nil when the
// route runs without one.
func agentJSONWriteApproval(r *http.Request, id string, route agentJSONWrite, body []byte) *bff.ApprovalRequest {
	if !route.approval || (route.dryRunBody && agentBodyIsDryRun(body)) {
		return nil
	}
	return &bff.ApprovalRequest{
		NodeID: id, Tool: route.tool, Risk: route.risk, Actor: agentWriteActor(r),
	}
}

// agentBodyIsDryRun reports whether a JSON body asks for a dry-run. The agent
// decodes the same bytes strictly and rejects unknown fields; this probe only
// decides whether an approval is needed, so a malformed body is treated as a
// write: the agent answers 422 before it ever verifies a token, and the raw
// bytes are forwarded unchanged so the approval hash covers what it parsed.
func agentBodyIsDryRun(body []byte) bool {
	if len(bytes.TrimSpace(body)) == 0 {
		return false
	}
	var probe struct {
		DryRun bool `json:"dry_run"`
	}
	return json.Unmarshal(body, &probe) == nil && probe.DryRun
}
