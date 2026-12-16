package api

// P3c: POST /v1/sites/{id}/backups/{backup_id}/clone is the third backup
// mutation the panel proxies. It creates a new site from an archive, so the
// tool is its own (sites.backup.clone, risk=write) and the body passes through
// untouched: the agent validates the new id and renders the new configuration.

import (
	"net/http"
	"testing"

	"saopanel/internal/bff"
)

// TestAgentSiteBackupCloneProxied pins the agent path, the sites.backup.clone
// approval (risk=write) and the untouched create body.
func TestAgentSiteBackupCloneProxied(t *testing.T) {
	assertAgentSiteWrite(t, siteWriteCase{
		name: "backup clone", method: http.MethodPost,
		path:      "/api/v1/sites/blog/backups/bak_9/clone",
		agentPath: "/v1/sites/blog/backups/bak_9/clone",
		body:      `{"id":"blog-copy","domains":["copy.example.com"]}`,
		tool:      "sites.backup.clone", risk: "write",
		forward: map[string]string{
			"Idempotency-Key": "idem-backup-clone", "Content-Type": "application/json",
		},
		status: http.StatusCreated, etag: `"site:blog-copy:1"`,
	})
}

// TestAgentSiteBackupCloneRoute covers the parser directly: the four-segment
// clone shape is the only POST that carries the clone tool, and a missing
// backup id, a deeper path or "trash" as the site id is not a clone.
func TestAgentSiteBackupCloneRoute(t *testing.T) {
	route, ok := agentSiteWriteRoute(http.MethodPost, "blog/backups/bak_9/clone", false)
	if !ok || route.tool != bff.ApprovalToolSitesBackupClone ||
		route.risk != bff.ApprovalRiskWrite {
		t.Fatalf("POST blog/backups/bak_9/clone = %+v ok=%v", route, ok)
	}
	for _, tc := range []struct {
		name     string
		method   string
		rest     string
		trailing bool
	}{
		{"get clone", http.MethodGet, "blog/backups/bak_9/clone", false},
		{"delete clone", http.MethodDelete, "blog/backups/bak_9/clone", false},
		{"collection clone", http.MethodPost, "blog/backups/clone", false},
		{"deep clone", http.MethodPost, "blog/backups/bak_9/clone/x", false},
		{"trash as site id", http.MethodPost, "trash/backups/bak_9/clone", false},
		{"trailing slash", http.MethodPost, "blog/backups/bak_9/clone", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, ok := agentSiteWriteRoute(tc.method, tc.rest, tc.trailing); ok {
				t.Fatalf("%s %q accepted as %+v", tc.method, tc.rest, got)
			}
		})
	}
}
