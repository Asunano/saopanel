package agentcore

// The typed confirms of the P13-3/P13-4 firewall operations. They run before
// the approval token is spent, so a mistyped phrase keeps the token usable and a
// wrong target is detected before any host write.

import (
	"encoding/json"
	"net/http"
	"strings"
)

func requireFirewallTypedConfirm(w http.ResponseWriter, r *http.Request,
	body []byte, phrase, rid string) bool {
	var payload struct {
		Confirm *string `json:"confirm"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.Confirm == nil {
		return writeConfirmError(w, rid, "confirm_required",
			`this operation must repeat its typed phrase in the body's "confirm" field`)
	}
	confirm := strings.TrimSpace(*payload.Confirm)
	if confirm == "" {
		return writeConfirmError(w, rid, "confirm_required",
			`this operation must repeat its typed phrase in the body's "confirm" field`)
	}
	if confirm != phrase {
		return writeConfirmError(w, rid, "confirm_mismatch",
			"confirm must be "+phrase)
	}
	return true
}

// init adds the P13-3/P13-4 risk classes. The table lives beside the approval
// gate; this file owns the ids of the routes that spend them.
func init() {
	toolRiskTable[apiToolFirewallEnable] = apiApprovalRiskDestructive
	toolRiskTable[apiToolFirewallDisable] = apiApprovalRiskDestructive
	toolRiskTable[apiToolFirewallPing] = apiApprovalRiskWrite
	toolRiskTable[apiToolFirewallBackendSwitch] = apiApprovalRiskWrite
	toolRiskTable[apiToolFirewallImport] = apiApprovalRiskDestructive
	toolRiskTable[apiToolFirewallTakeover] = apiApprovalRiskDestructive
}
