package agentcore

// Docker host confirm gates (P10 T1/T3). They live beside the tool catalogue so
// api_approval_tools.go stays inside the architecture budget. Each one derives
// the required phrase from the route/verb, never from a free-form body string.

import (
	"encoding/json"
	"net/http"
	"strings"
)

// requireDockerHostInstallConfirm is the destructive gate for host install:
// the body repeats the literal install token, and the approval token binds it.
func requireDockerHostInstallConfirm(w http.ResponseWriter, r *http.Request, body []byte, rid string) bool {
	var payload struct {
		Confirm string `json:"confirm"`
	}
	if err := json.Unmarshal(body, &payload); err != nil ||
		payload.Confirm != dockerHostInstallConfirm {
		return writeConfirmError(w, rid, "confirm_mismatch", `confirm must be "install"`)
	}
	return true
}

// requireDockerHostUninstallConfirm is the destructive gate for the engine
// uninstall: the body must repeat the operator phrase. keep_data is covered by
// the body hash, so the token authorises one exact data decision.
func requireDockerHostUninstallConfirm(w http.ResponseWriter, r *http.Request, body []byte, rid string) bool {
	var payload struct {
		Confirm string `json:"confirm"`
	}
	if err := json.Unmarshal(body, &payload); err != nil ||
		payload.Confirm != dockerUninstallConfirm {
		return writeConfirmError(w, rid, "confirm_mismatch",
			`confirm must be "UNINSTALL DOCKER"`)
	}
	return true
}

// dockerServiceConfirmPhrase is duplicated from agentcore's service file on
// purpose: the panel-side verifier and the agent must agree before the approval
// token is spent, and the agent checks the same phrase again.
func dockerServiceConfirmPhrase(verb string) (string, bool) {
	switch verb {
	case "start":
		return "START DOCKER", true
	case "stop":
		return "STOP DOCKER", true
	case "restart":
		return "RESTART DOCKER", true
	default:
		return "", false
	}
}

// requireDockerHostServiceConfirm binds the confirmation to the verb. A wrong
// phrase, an empty verb or a missing confirm refuses the call before the token is
// consumed, so no init-system command runs.
func requireDockerHostServiceConfirm(w http.ResponseWriter, r *http.Request,
	body []byte, rid string) bool {
	var payload struct {
		ServiceAction string `json:"service_action"`
		Confirm       string `json:"confirm"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return writeConfirmError(w, rid, "confirm_required", "service request is not valid JSON")
	}
	want, ok := dockerServiceConfirmPhrase(strings.ToLower(strings.TrimSpace(payload.ServiceAction)))
	if !ok {
		return writeConfirmError(w, rid, "confirm_required", "service_action must be start, stop or restart")
	}
	if strings.TrimSpace(payload.Confirm) != want {
		return writeConfirmError(w, rid, "confirm_mismatch", "confirm must be "+want)
	}
	return true
}
