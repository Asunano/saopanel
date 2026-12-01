package database

// Removing a server from the panel is not a database drop. The row, its
// catalog entries and its backup metadata leave the panel database; the real
// server, its databases and the retained dump files stay untouched.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/paths"
)

// ServerUnregisterResult is the complete account of what the panel removed and
// what it deliberately left alone.
type ServerUnregisterResult struct {
	Unregistered        string   `json:"unregistered"`
	Engine              string   `json:"engine"`
	ManagementMode      string   `json:"management_mode"`
	CatalogDatabases    int      `json:"catalog_databases"`
	BackupRecords       int      `json:"backup_records"`
	BackupFilesRetained int      `json:"backup_files_retained"`
	SiteBindings        int      `json:"site_bindings"`
	SecretRemoved       bool     `json:"secret_removed"`
	Warnings            []string `json:"warnings"`
}

// UnregisterServer removes one adopted/read-only server from the panel. It
// never contacts the server and never deletes a real database or backup file.
// Managed servers must be stopped and uninstalled through their application
// lifecycle; site-bound catalogs must be unbound first.
func (m *Module) UnregisterServer(ctx context.Context, id, confirm string) (ServerUnregisterResult, error) {
	if err := requireAdmin(ctx); err != nil {
		return ServerUnregisterResult{}, err
	}
	id = strings.TrimSpace(id)
	if !sourceID.MatchString(id) {
		return ServerUnregisterResult{}, coded(CodePathInvalid, "invalid database server id")
	}
	if confirm != id {
		return ServerUnregisterResult{}, coded(CodeConfirmInvalid, "confirm must equal the server id")
	}

	mu := m.lock(id)
	mu.Lock()
	defer mu.Unlock()

	srv, err := m.servers.GetServer(ctx, id)
	if err != nil {
		return ServerUnregisterResult{}, err
	}
	if err := m.guardServerUnregister(ctx, srv); err != nil {
		return ServerUnregisterResult{}, err
	}
	catalog, err := m.servers.CountServerDatabases(ctx, id)
	if err != nil {
		return ServerUnregisterResult{}, err
	}
	backups, err := m.servers.CountServerBackups(ctx, id)
	if err != nil {
		return ServerUnregisterResult{}, err
	}
	files, warnings := m.retainedServerBackupFiles(id)
	if err := m.deleteServerForUnregister(ctx, srv); err != nil {
		return ServerUnregisterResult{}, err
	}
	res := ServerUnregisterResult{
		Unregistered: srv.ID, Engine: srv.Engine, ManagementMode: srv.ManagementMode,
		CatalogDatabases: catalog, BackupRecords: backups,
		BackupFilesRetained: files, SiteBindings: 0, SecretRemoved: true,
		Warnings: warnings,
	}
	if err := m.cleanupUnregisteredServerSecrets(id); err != nil {
		res.SecretRemoved = false
		m.auditServerUnregisterSecretFailure(ctx, srv, res, err)
		return ServerUnregisterResult{}, coded(CodeSecretCleanup,
			fmt.Sprintf("database server %s row was deleted, but its secret file still exists "+
				"and could not be removed: %v", id, err))
	}
	m.audit(ctx, "database.server_unregister", id, srv.Engine, serverUnregisterAuditExtra(res))
	return res, nil
}

func (m *Module) guardServerUnregister(ctx context.Context, srv Server) error {
	switch srv.ManagementMode {
	case managementManaged:
		return m.rejectManagedServerUnregister(ctx, srv)
	case managementAdopted, managementReadonly:
	default:
		return m.rejectUnsupportedModeServerUnregister(ctx, srv)
	}
	bindings, err := m.servers.CountServerSiteBindings(ctx, srv.ID)
	if err != nil {
		return err
	}
	if bindings > 0 {
		return m.rejectBoundServerUnregister(ctx, srv, bindings)
	}
	return nil
}

func (m *Module) rejectManagedServerUnregister(ctx context.Context, srv Server) error {
	msg := fmt.Sprintf("database server %s is managed by the panel; stop and uninstall the "+
		"panel-managed MariaDB/PostgreSQL application before unregistering it", srv.ID)
	m.audit(ctx, "database.server_unregister", srv.ID, srv.Engine, map[string]any{
		"management_mode": srv.ManagementMode,
		"rejected":        CodeServerManaged,
		"reason":          msg,
	})
	return coded(CodeServerManaged, msg)
}

func (m *Module) rejectUnsupportedModeServerUnregister(ctx context.Context, srv Server) error {
	msg := fmt.Sprintf("database server %s has unsupported management mode %q; "+
		"only adopted and read-only servers can be unregistered", srv.ID, srv.ManagementMode)
	m.audit(ctx, "database.server_unregister", srv.ID, srv.Engine, map[string]any{
		"management_mode": srv.ManagementMode,
		"rejected":        CodeServerMode,
		"reason":          msg,
	})
	return coded(CodeServerMode, msg)
}

func (m *Module) rejectBoundServerUnregister(ctx context.Context, srv Server, bindings int) error {
	msg := fmt.Sprintf("database server %s still has %d site database binding(s); "+
		"unbind them in the site details before unregistering it", srv.ID, bindings)
	m.audit(ctx, "database.server_unregister", srv.ID, srv.Engine, map[string]any{
		"management_mode": srv.ManagementMode,
		"site_bindings":   bindings,
		"rejected":        CodeServerBound,
		"reason":          msg,
	})
	return coded(CodeServerBound, msg)
}

func (m *Module) deleteServerForUnregister(ctx context.Context, srv Server) error {
	deleted, err := m.servers.DeleteServerUnlessSiteBound(ctx, srv.ID)
	if err != nil {
		return coded(CodeInternal, "cannot delete database server: "+err.Error())
	}
	if deleted {
		return nil
	}
	bindings, err := m.servers.CountServerSiteBindings(ctx, srv.ID)
	if err != nil {
		return err
	}
	if bindings > 0 {
		return m.rejectBoundServerUnregister(ctx, srv, bindings)
	}
	if _, err := m.servers.GetServer(ctx, srv.ID); err != nil {
		return err
	}
	return coded(CodeInternal, "database server row could not be deleted; retry")
}

func (m *Module) cleanupUnregisteredServerSecrets(id string) error {
	if strings.TrimSpace(m.deps.DataDir) == "" {
		return nil
	}
	if err := m.removeServerAdminSecret(id); err != nil {
		return err
	}
	return m.removeServerMonitorSecret(id)
}

// retainedServerBackupFiles counts the dump files the unregister deliberately
// leaves on disk. Counting is best effort: an unreadable tree adds a warning
// but never blocks removing the panel record.
func (m *Module) retainedServerBackupFiles(id string) (int, []string) {
	warnings := make([]string, 0, 2)
	if strings.TrimSpace(m.deps.DataDir) == "" {
		return 0, append(warnings,
			"database data directory is not configured; retained backup files were not counted")
	}
	root := paths.Under(m.deps.DataDir).DatabaseBackups(id)
	count := 0
	err := filepath.WalkDir(root, func(_ string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Type().IsRegular() {
			count++
		}
		return nil
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		warnings = append(warnings, fmt.Sprintf(
			"cannot count database backup files under state/backups/databases/%s: %v", id, err))
	}
	if count > 0 {
		warnings = append(warnings, fmt.Sprintf(
			"database backup files under state/backups/databases/%s were left in place", id))
	}
	return count, warnings
}

func serverUnregisterAuditExtra(res ServerUnregisterResult) map[string]any {
	return map[string]any{
		"management_mode":       res.ManagementMode,
		"catalog_databases":     res.CatalogDatabases,
		"backup_records":        res.BackupRecords,
		"backup_files_retained": res.BackupFilesRetained,
		"site_bindings":         res.SiteBindings,
		"secret_removed":        res.SecretRemoved,
		"warnings":              res.Warnings,
	}
}

func (m *Module) auditServerUnregisterSecretFailure(ctx context.Context, srv Server,
	res ServerUnregisterResult, cause error) {
	extra := serverUnregisterAuditExtra(res)
	extra["error"] = CodeSecretCleanup
	extra["reason"] = cause.Error()
	m.audit(ctx, "database.server_unregister_secret_cleanup_failed", srv.ID, srv.Engine, extra)
}
