package api

// P3c: the BFF half of DELETE /v1/sites/{id}/backups/{backup_id}. It lives in
// its own file for the same reason the create's does — the P3d-2 table is at
// the 400-line budget — and reuses that table's assertion helper so the route,
// the approval and the body checks stay identical to every other site write.

import (
	"net/http"
	"testing"

	"saopanel/internal/bff"
)

// TestAgentSiteBackupDeleteProxied pins the agent path, the exact confirmation
// body the approval hash binds (the BFF forwards it verbatim; the agent is the
// one that compares it) and the sites.backup.delete approval at risk=write.
func TestAgentSiteBackupDeleteProxied(t *testing.T) {
	assertAgentSiteWrite(t, siteWriteCase{
		name: "backup delete", method: http.MethodDelete,
		path: "/api/v1/sites/blog/backups/bak_9", agentPath: "/v1/sites/blog/backups/bak_9",
		body: `{"confirm":"bak_9"}`, tool: "sites.backup.delete", risk: "write",
		forward: map[string]string{
			"Idempotency-Key": "idem-backup-delete", "Content-Type": "application/json",
		},
		status: http.StatusOK,
	})
}

// TestAgentSiteBackupDeleteRoute covers the parser directly: only the item
// DELETE is a backup delete, the collection has no DELETE, clone has no route
// yet (restore has its own token since P3c), and "trash" never becomes the site
// id of one.
func TestAgentSiteBackupDeleteRoute(t *testing.T) {
	route, ok := agentSiteWriteRoute(http.MethodDelete, "blog/backups/bak_9", false)
	if !ok || route.tool != bff.ApprovalToolSitesBackupDelete ||
		route.risk != bff.ApprovalRiskWrite {
		t.Fatalf("DELETE blog/backups/bak_9 = %+v ok=%v", route, ok)
	}
	for _, tc := range []struct {
		name     string
		method   string
		rest     string
		trailing bool
	}{
		{"delete collection", http.MethodDelete, "blog/backups", false},
		{"put item", http.MethodPut, "blog/backups/bak_9", false},
		{"post item", http.MethodPost, "blog/backups/bak_9", false},
		{"unknown action", http.MethodPost, "blog/backups/bak_9/copy", false},
		{"deeper item", http.MethodDelete, "blog/backups/bak_9/extra", false},
		{"trash as site id", http.MethodDelete, "trash/backups/bak_9", false},
		{"dot segment", http.MethodDelete, "blog/backups/./bak_9", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, ok := agentSiteWriteRoute(tc.method, tc.rest, tc.trailing); ok {
				t.Fatalf("%s %q accepted as %+v", tc.method, tc.rest, got)
			}
		})
	}
}
