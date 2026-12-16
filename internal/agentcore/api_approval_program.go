package agentcore

// P9-2: the §4.7 confirm of the program admin-connection action. The target is
// the program id from the path, never a body field: replacing the credential a
// server's management session depends on must not be confirmable by naming
// something else. Kept in its own file because api_approval_tools.go is at the
// 400-line budget.

import (
	"encoding/json"
	"net/http"
	"strings"
)

// requireDatabaseProgramConfirm checks that the body repeats the program id
// from /v1/database/programs/{id}/admin-connection. A path outside that shape
// has no target this tool can confirm, so it is refused before the approval is
// spent rather than after.
func requireDatabaseProgramConfirm(w http.ResponseWriter, r *http.Request,
	body []byte, rid string) bool {
	segs, ok := databasePathSegments(r.URL.Path)
	if !ok || segs == nil || len(segs) != 3 ||
		segs[0] != databaseRoutePrograms || segs[2] != databaseProgramAdminConnectionRoute {
		return writeConfirmError(w, rid, "confirm_required",
			"initializing an admin connection has no program id to confirm")
	}
	var payload struct {
		Confirm *string `json:"confirm"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.Confirm == nil {
		return writeConfirmError(w, rid, "confirm_required",
			`initializing an admin connection must repeat the program id in the body's "confirm" field`)
	}
	confirm := strings.TrimSpace(*payload.Confirm)
	if confirm != segs[1] {
		return writeConfirmError(w, rid, "confirm_mismatch",
			"confirm does not name the program this call initializes")
	}
	return true
}
