package api

// BFF normalization for the system takeover. The target and confirm are the
// browser's; the guard port list defaults to the panel's own port plus SSH, the
// same rule the UFW enable route uses. The normalized bytes are what the agent
// hashes, so an approval token can never drift from the guard list.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// normalizeFirewallTakeoverBody keeps an explicit non-empty guard_ports and
// otherwise injects [panel port, 22]. An empty object stays an object: the agent
// answers firewall_target_required, never what the body failed to say.
func normalizeFirewallTakeoverBody(body []byte, panelListen string) ([]byte, error) {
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
		encoded, err := json.Marshal(defaultFirewallEnableGuardPorts(panelListen))
		if err != nil {
			return nil, err
		}
		top["guard_ports"] = encoded
	}
	return json.Marshal(top)
}

// normalizeFirewallTakeoverReadBody applies the same default to the read-shaped
// preview, so preview and apply check the same ports.
func (o Options) normalizeFirewallTakeoverReadBody(w http.ResponseWriter, r *http.Request) bool {
	body, ok := readAgentWriteBody(w, r)
	if !ok {
		return false
	}
	normalized, err := normalizeFirewallTakeoverBody(body, o.PanelListen)
	if err != nil {
		writeAgentNormalizeError(w, err)
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(normalized))
	return true
}
