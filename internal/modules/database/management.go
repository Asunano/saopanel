package database

import (
	"context"
	"strings"

	"saopanel/internal/core/approval"
)

// Management returns the safe management gate for one source. It never returns
// the admin DSN or its path.
func (m *Module) Management(ctx context.Context, id string) (ManagementInfo, error) {
	if err := requireAdmin(ctx); err != nil {
		return ManagementInfo{}, err
	}
	src, err := m.source(ctx, id)
	if err != nil {
		return ManagementInfo{}, err
	}
	return ManagementInfo{
		Source:                  src,
		AdminCredentialRequired: src.Engine != engineSQLite,
		Supported:               true,
	}, nil
}

// EnableManagement is the explicit high-privilege gate. Remote engines need an
// admin DSN; SQLite has no users/password and therefore no admin secret.
func (m *Module) EnableManagement(ctx context.Context, id, adminDSN, confirm string) (Source, error) {
	if err := requireAdmin(ctx); err != nil {
		m.audit(ctx, "database.management_enable", id, "", map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	src, err := m.source(ctx, id)
	if err != nil {
		m.audit(ctx, "database.management_enable", id, "", map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	if strings.TrimSpace(confirm) != id {
		err := coded(CodeConfirmInvalid, "confirm must equal the database id")
		m.audit(ctx, "database.management_enable", id, src.Engine, map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	if src.Engine == engineSQLite && strings.TrimSpace(adminDSN) != "" {
		err := coded(CodeManagementUnsupported, "SQLite does not use an admin DSN")
		m.audit(ctx, "database.management_enable", id, src.Engine, map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	if src.Engine == engineSQLite {
		src, err = m.st.SetManagement(ctx, id, true, false)
		if err != nil {
			m.audit(ctx, "database.management_enable", id, src.Engine, map[string]any{"error": codeOf(err)})
			return Source{}, err
		}
		m.audit(ctx, "database.management_enable", id, src.Engine, map[string]any{"enabled": true})
		return src, nil
	}
	return m.enableRemoteManagement(ctx, src, adminDSN)
}

func (m *Module) enableRemoteManagement(ctx context.Context, src Source, adminDSN string) (Source, error) {
	spec, err := parseRemoteDSN(src.Engine, adminDSN)
	if err != nil {
		m.audit(ctx, "database.management_enable", src.ID, src.Engine, map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	s, err := openAdminSpec(ctx, spec)
	if err != nil {
		m.audit(ctx, "database.management_enable", src.ID, src.Engine, map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	var n int
	err = s.conn.QueryRowContext(ctx, "SELECT 1").Scan(&n)
	s.Close()
	if err != nil {
		err = remoteError(src.Engine, err)
		m.audit(ctx, "database.management_enable", src.ID, src.Engine, map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	tmp, final, err := m.stageAdminSecret(src.ID, spec.secretDSN)
	if err != nil {
		m.audit(ctx, "database.management_enable", src.ID, src.Engine, map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	updated, err := m.st.SetManagement(ctx, src.ID, true, true)
	if err != nil {
		m.discardSecret(tmp)
		m.audit(ctx, "database.management_enable", src.ID, src.Engine, map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	if err := renameSecret(tmp, final); err != nil {
		_, _ = m.st.SetManagement(ctx, src.ID, false, false)
		m.discardSecret(tmp)
		m.audit(ctx, "database.management_enable", src.ID, src.Engine, map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	m.audit(ctx, "database.management_enable", src.ID, src.Engine, map[string]any{"enabled": true})
	return updated, nil
}

func (m *Module) DisableManagement(ctx context.Context, id string) (Source, error) {
	if err := requireAdmin(ctx); err != nil {
		m.audit(ctx, "database.management_disable", id, "", map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	src, err := m.source(ctx, id)
	if err != nil {
		m.audit(ctx, "database.management_disable", id, "", map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	if src.HasAdminSecret {
		if err := m.removeAdminSecret(id); err != nil {
			m.audit(ctx, "database.management_disable", id, src.Engine, map[string]any{"error": codeOf(err)})
			return Source{}, err
		}
	}
	src, err = m.st.SetManagement(ctx, id, false, false)
	if err != nil {
		m.audit(ctx, "database.management_disable", id, src.Engine, map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	m.audit(ctx, "database.management_disable", id, src.Engine, map[string]any{"enabled": false})
	return src, nil
}

func requireAdmin(ctx context.Context) error {
	if approval.RoleFrom(ctx) != "admin" {
		return coded(CodeAdminRequired, "administrator role required")
	}
	return nil
}
