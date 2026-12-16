package api

// P3c: POST /v1/sites/{id}/backups/{backup_id}/restore is the second backup
// mutation the panel proxies. It is destructive, so the tool is its own token
// and the confirm travels in the body the approval hash binds; the case reuses
// the P3d-2 table's assertion helper.

import (
	"net/http"
	"testing"

	"saopanel/internal/bff"
)

// TestAgentSiteBackupRestoreProxied pins the agent path, the
// sites.backup.restore approval (risk=destructive) and the untouched body that
// carries confirm=<backup_id> for the agent's verifier.
func TestAgentSiteBackupRestoreProxied(t *testing.T) {
	assertAgentSiteWrite(t, siteWriteCase{
		name: "backup restore", method: http.MethodPost,
		path:      "/api/v1/sites/blog/backups/bak_9/restore",
		agentPath: "/v1/sites/blog/backups/bak_9/restore",
		body:      `{"confirm":"bak_9"}`, tool: "sites.backup.restore",
		risk: "destructive",
		forward: map[string]string{
			"Idempotency-Key": "idem-backup-restore", "Content-Type": "application/json",
		},
		status: http.StatusOK, etag: `"site:blog:2"`,
	})
}

// TestAgentSiteBackupRestoreRoute covers the parser directly: the four-segment
// restore shape is the only POST that carries the restore tool, and "trash"
// never becomes the site id of one.
func TestAgentSiteBackupRestoreRoute(t *testing.T) {
	route, ok := agentSiteWriteRoute(http.MethodPost, "blog/backups/bak_9/restore", false)
	if !ok || route.tool != bff.ApprovalToolSitesBackupRestore ||
		route.risk != bff.ApprovalRiskDestructive {
		t.Fatalf("POST blog/backups/bak_9/restore = %+v ok=%v", route, ok)
	}
	for _, tc := range []struct {
		name     string
		method   string
		rest     string
		trailing bool
	}{
		{"get restore", http.MethodGet, "blog/backups/bak_9/restore", false},
		{"delete restore", http.MethodDelete, "blog/backups/bak_9/restore", false},
		{"unknown action", http.MethodPost, "blog/backups/bak_9/copy", false},
		{"item only", http.MethodPost, "blog/backups/bak_9", false},
		{"deep restore", http.MethodPost, "blog/backups/bak_9/restore/x", false},
		{"trash as site id", http.MethodPost, "trash/backups/bak_9/restore", false},
		{"trailing slash", http.MethodPost, "blog/backups/bak_9/restore", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, ok := agentSiteWriteRoute(tc.method, tc.rest, tc.trailing); ok {
				t.Fatalf("%s %q accepted as %+v", tc.method, tc.rest, got)
			}
		})
	}
}
