package api

// P3c: POST /v1/sites/{id}/backups is the one backup mutation the panel
// proxies. The case lives in its own file because the P3d-2 table is already at
// the 400-line budget; it reuses that table's assertion helper so the route,
// the approval and the body checks stay exactly the same.

import (
	"net/http"
	"testing"

	"saopanel/internal/bff"
)

// TestAgentSiteBackupWriteProxied pins the agent path, the sites.backup
// approval (risk=write, the agent's own class for the create route) and the
// untouched body the approval hash binds.
func TestAgentSiteBackupWriteProxied(t *testing.T) {
	assertAgentSiteWrite(t, siteWriteCase{
		name: "backup create", method: http.MethodPost,
		path: "/api/v1/sites/blog/backups", agentPath: "/v1/sites/blog/backups",
		body: `{}`, tool: "sites.backup", risk: "write",
		forward: map[string]string{
			"Idempotency-Key": "idem-backup", "Content-Type": "application/json",
		},
		status: http.StatusCreated, etag: `"sitebak:bak_9:ready:1"`,
	})
}

// TestAgentSiteBackupWriteRoute covers the parser directly: only the collection
// POST is a backup write; the restore action has its own token (P3c) and clone
// has no route yet. "trash" never becomes the site id of one.
func TestAgentSiteBackupWriteRoute(t *testing.T) {
	route, ok := agentSiteWriteRoute(http.MethodPost, "blog/backups", false)
	if !ok || route.tool != bff.ApprovalToolSitesBackup || route.risk != bff.ApprovalRiskWrite {
		t.Fatalf("POST blog/backups = %+v ok=%v", route, ok)
	}
	for _, tc := range []struct {
		name     string
		method   string
		rest     string
		trailing bool
	}{
		{"delete collection", http.MethodDelete, "blog/backups", false},
		{"put collection", http.MethodPut, "blog/backups", false},
		{"trash as site id", http.MethodPost, "trash/backups", false},
		{"unknown action", http.MethodPost, "blog/backups/bak_9/copy", false},
		{"deep collection", http.MethodPost, "blog/backups/extra", false},
		{"trailing slash", http.MethodPost, "blog/backups", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, ok := agentSiteWriteRoute(tc.method, tc.rest, tc.trailing); ok {
				t.Fatalf("%s %q accepted as %+v", tc.method, tc.rest, got)
			}
		})
	}
}
