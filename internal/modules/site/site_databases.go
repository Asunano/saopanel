package site

// Site/database relationships are a human administrator action. The admin
// session is the gate; there is no AI approval nonce on this path. The store
// proves that the site, server and database are real before it writes anything.

import (
	"context"
	"errors"
	"strings"
	"unicode"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	sitemodel "saopanel/internal/site"
)

const (
	// CodeAdminRequired is the site module's own admin gate.
	CodeAdminRequired = "site_admin_required"
	// CodeDatabaseServerNotFound means the chosen server is not in the catalog.
	CodeDatabaseServerNotFound = "database_server_not_found"
	// CodeDatabaseNotFound means the chosen database is not under that server.
	CodeDatabaseNotFound = "database_not_found"
	// CodeDatabaseBindingNotFound means the database is not bound to the site.
	CodeDatabaseBindingNotFound = "database_binding_not_found"
	// CodeDatabaseBindingInvalid means the bind request is malformed.
	CodeDatabaseBindingInvalid = "database_binding_invalid"
	// CodeDatabaseBindingStore means this panel has no binding table.
	CodeDatabaseBindingStore = "database_binding_store_unavailable"
)

const maxDatabasePurpose = 200

// DatabaseBindingStore is the relationship store. It is narrow so the site
// module's existing fakes do not grow three methods they never use.
type DatabaseBindingStore interface {
	ListSiteDatabases(ctx context.Context, siteID string) ([]sitemodel.SiteDatabase, error)
	BindSiteDatabase(ctx context.Context, siteID, serverID, databaseID, purpose string) (sitemodel.SiteDatabase, error)
	UnbindSiteDatabase(ctx context.Context, siteID, databaseID string) error
}

var _ DatabaseBindingStore = (*sitemodel.Store)(nil)

// SiteDatabaseList is the database tab's payload.
type SiteDatabaseList struct {
	SiteID    string                   `json:"site_id"`
	Databases []sitemodel.SiteDatabase `json:"databases"`
	Count     int                      `json:"count"`
}

// BindSiteDatabaseInput is the direct human bind request.
type BindSiteDatabaseInput struct {
	ServerID   string `json:"server_id"`
	DatabaseID string `json:"database_id"`
	Purpose    string `json:"purpose,omitempty"`
}

// SiteDatabases lists one site's bound databases.
func (m *Module) SiteDatabases(ctx context.Context, siteID string) (SiteDatabaseList, error) {
	if err := siteAdmin(ctx); err != nil {
		return SiteDatabaseList{}, err
	}
	if _, err := m.requireSite(ctx, siteID); err != nil {
		return SiteDatabaseList{}, err
	}
	bs, err := m.bindingStore()
	if err != nil {
		return SiteDatabaseList{}, err
	}
	rows, err := bs.ListSiteDatabases(ctx, siteID)
	if err != nil {
		return SiteDatabaseList{}, siteDatabaseError(err)
	}
	return SiteDatabaseList{SiteID: siteID, Databases: rows, Count: len(rows)}, nil
}

// BindSiteDatabase binds an existing catalog database to a site. Binding the
// same pair again is idempotent and only updates the purpose.
func (m *Module) BindSiteDatabase(ctx context.Context, siteID string, in BindSiteDatabaseInput) (sitemodel.SiteDatabase, error) {
	if err := siteAdmin(ctx); err != nil {
		return sitemodel.SiteDatabase{}, err
	}
	if _, err := m.requireSite(ctx, siteID); err != nil {
		return sitemodel.SiteDatabase{}, err
	}
	serverID := strings.TrimSpace(in.ServerID)
	databaseID := strings.TrimSpace(in.DatabaseID)
	if serverID == "" || databaseID == "" {
		return sitemodel.SiteDatabase{}, coded(CodeDatabaseBindingInvalid,
			"server_id and database_id are required")
	}
	purpose, err := normalizeDatabasePurpose(in.Purpose)
	if err != nil {
		return sitemodel.SiteDatabase{}, err
	}
	bs, err := m.bindingStore()
	if err != nil {
		return sitemodel.SiteDatabase{}, err
	}
	row, err := bs.BindSiteDatabase(ctx, siteID, serverID, databaseID, purpose)
	if err != nil {
		return sitemodel.SiteDatabase{}, siteDatabaseError(err)
	}
	m.auditDatabaseBinding(ctx, "site.database.bind", siteID, row)
	return row, nil
}

// UnbindSiteDatabase removes one relationship after the operator types the
// database name. It never deletes the database or its data.
func (m *Module) UnbindSiteDatabase(ctx context.Context, siteID, databaseID, confirm string) error {
	if err := siteAdmin(ctx); err != nil {
		return err
	}
	if _, err := m.requireSite(ctx, siteID); err != nil {
		return err
	}
	bs, err := m.bindingStore()
	if err != nil {
		return err
	}
	rows, err := bs.ListSiteDatabases(ctx, siteID)
	if err != nil {
		return siteDatabaseError(err)
	}
	var target sitemodel.SiteDatabase
	for _, row := range rows {
		if row.DatabaseID == databaseID {
			target = row
			break
		}
	}
	if target.DatabaseID == "" {
		return coded(CodeDatabaseBindingNotFound, "database is not bound to this site")
	}
	if strings.TrimSpace(confirm) != target.DatabaseName {
		return coded(CodeConfirmRequired, "confirm must equal the database name")
	}
	if err := bs.UnbindSiteDatabase(ctx, siteID, databaseID); err != nil {
		return siteDatabaseError(err)
	}
	m.auditDatabaseBinding(ctx, "site.database.unbind", siteID, target)
	return nil
}

func (m *Module) requireSite(ctx context.Context, siteID string) (sitemodel.Site, error) {
	st, err := m.store()
	if err != nil {
		return sitemodel.Site{}, err
	}
	v, err := st.Get(ctx, siteID)
	if err != nil {
		if isNotFound(err) {
			return sitemodel.Site{}, coded(CodeSiteNotFound, "site not found: "+siteID)
		}
		return sitemodel.Site{}, err
	}
	return v, nil
}

func (m *Module) bindingStore() (DatabaseBindingStore, error) {
	if m.deps.Bindings == nil {
		return nil, coded(CodeDatabaseBindingStore, "this panel has no site/database table")
	}
	return m.deps.Bindings, nil
}

func normalizeDatabasePurpose(raw string) (string, error) {
	purpose := strings.TrimSpace(raw)
	if len(purpose) > maxDatabasePurpose {
		return "", coded(CodeDatabaseBindingInvalid,
			"purpose must be 200 characters or fewer")
	}
	for _, r := range purpose {
		if unicode.IsControl(r) {
			return "", coded(CodeDatabaseBindingInvalid,
				"purpose must not contain control characters")
		}
	}
	return purpose, nil
}

func siteAdmin(ctx context.Context) error {
	if approval.RoleFrom(ctx) != "admin" {
		return coded(CodeAdminRequired, "administrator role required")
	}
	return nil
}

func siteDatabaseError(err error) error {
	switch {
	case errors.Is(err, sitemodel.ErrNotFound):
		return coded(CodeSiteNotFound, err.Error())
	case errors.Is(err, sitemodel.ErrDatabaseServerNotFound):
		return coded(CodeDatabaseServerNotFound, err.Error())
	case errors.Is(err, sitemodel.ErrDatabaseNotFound):
		return coded(CodeDatabaseNotFound, err.Error())
	case errors.Is(err, sitemodel.ErrSiteDatabaseNotFound):
		return coded(CodeDatabaseBindingNotFound, err.Error())
	default:
		return err
	}
}

func (m *Module) auditDatabaseBinding(ctx context.Context, event, siteID string, row sitemodel.SiteDatabase) {
	audit.Emit(ctx, audit.Event{
		Event: event, Module: Name, Actor: approval.ActorFrom(ctx),
		Tool: "site.databases", Extra: map[string]any{
			"site_id": siteID, "server_id": row.ServerID,
			"database_id": row.DatabaseID, "database": row.DatabaseName,
		},
	})
}
