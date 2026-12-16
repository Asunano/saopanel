package api

// BFF-side normalization for the one firewall write whose safety depends on the
// panel's own listen port: an enable request gets [panel port, 22] as its guard
// list unless the browser supplied an explicit list. The agent then refuses to
// enable an inactive UFW unless each guard port has an any-source allow rule.

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

func normalizeFirewallEnableBody(body []byte, panelListen string) ([]byte, error) {
	top := map[string]json.RawMessage{}
	trimmed := strings.TrimSpace(string(body))
	if trimmed != "" {
		if err := json.Unmarshal(body, &top); err != nil {
			return nil, errFirewallArgs
		}
	}
	present, err := firewallGuardPortsPresent(top)
	if err != nil {
		return nil, err
	}
	if !present {
		ports := defaultFirewallEnableGuardPorts(panelListen)
		encoded, err := json.Marshal(ports)
		if err != nil {
			return nil, err
		}
		top["guard_ports"] = encoded
	}
	out, err := json.Marshal(top)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func firewallGuardPortsPresent(top map[string]json.RawMessage) (bool, error) {
	raw, ok := top["guard_ports"]
	if !ok || isJSONNull(raw) {
		return false, nil
	}
	var ports []int
	if err := json.Unmarshal(raw, &ports); err != nil {
		return false, errFirewallArgs
	}
	return len(ports) > 0, nil
}

// defaultFirewallEnableGuardPorts is the panel's port plus SSH. HTTP/HTTPS are
// not guard requirements: a reverse proxy may own them, and refusing to enable
// UFW because 80 is closed would be an unrelated availability demand.
func defaultFirewallEnableGuardPorts(panelListen string) []int {
	out := make([]int, 0, 2)
	seen := map[int]bool{}
	add := func(port int) {
		if port < 1 || port > 65535 || seen[port] {
			return
		}
		seen[port] = true
		out = append(out, port)
	}
	add(firewallPanelPort(panelListen))
	add(22)
	return out
}

// writeAgentNormalizeError is the one 422/500 mapping for a BFF-side body
// normalization: a browser shape error is 422, a wiring/encoding error is 500.
func writeAgentNormalizeError(w http.ResponseWriter, err error) {
	if errors.Is(err, errFirewallArgs) {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid",
			"the firewall body must be a JSON object with a rule")
		return
	}
	writeError(w, http.StatusInternalServerError, "internal",
		"cannot normalize the firewall body")
}
