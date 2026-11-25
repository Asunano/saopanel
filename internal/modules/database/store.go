package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"saopanel/internal/store/writer"
)

type sourceStore struct {
	db  *sql.DB
	w   *writer.Writer
	now func() time.Time
}

func newSourceStore(db *sql.DB, w *writer.Writer, now func() time.Time) *sourceStore {
	if now == nil {
		now = time.Now
	}
	return &sourceStore{db: db, w: w, now: now}
}

func (s *sourceStore) ready() error {
	if s == nil || s.db == nil || s.w == nil {
		return coded(CodeNoStore, "this panel has no database registry")
	}
	return nil
}

const sourceColumns = `id, engine, display_name, dsn_redacted, secret_ref,
	sqlite_path, query_enabled, created_at, updated_at, last_ok_at, last_error_code,
	management_enabled, admin_secret_ref, managed_at`

func (s *sourceStore) Insert(ctx context.Context, v Source) (Source, error) {
	if err := s.ready(); err != nil {
		return Source{}, err
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM sp_database_sources WHERE id = ?`, v.ID).Scan(&n); err != nil {
		return Source{}, err
	}
	if n > 0 {
		return Source{}, coded(CodeExists, "database already registered: "+v.ID)
	}
	now := s.now().UTC()
	v.CreatedAt, v.UpdatedAt = now, now
	secretRef := ""
	if v.HasSecret {
		secretRef = v.ID + ".dsn"
	}
	if err := s.w.Exec(ctx, `INSERT INTO sp_database_sources
			(id, engine, display_name, dsn_redacted, secret_ref, sqlite_path,
			 query_enabled, created_at, updated_at, last_ok_at, last_error_code,
			 management_enabled, admin_secret_ref, managed_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		v.ID, v.Engine, v.DisplayName, v.DSNRedacted, secretRef, v.SQLitePath,
		boolInt(v.QueryEnabled), now.UnixMilli(), now.UnixMilli(), timeToMilli(v.LastOKAt), v.LastErrorCode,
		0, "", 0); err != nil {
		return Source{}, err
	}
	return s.Get(ctx, v.ID)
}

func (s *sourceStore) Get(ctx context.Context, id string) (Source, error) {
	if err := s.ready(); err != nil {
		return Source{}, err
	}
	row := s.db.QueryRowContext(ctx, `SELECT `+sourceColumns+` FROM sp_database_sources WHERE id = ?`, id)
	v, err := scanSource(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Source{}, coded(CodeNotFound, "database not found: "+id)
	}
	return v, err
}

func (s *sourceStore) List(ctx context.Context) ([]Source, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+sourceColumns+` FROM sp_database_sources ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Source, 0, 8)
	for rows.Next() {
		v, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *sourceStore) Delete(ctx context.Context, id string) error {
	if err := s.ready(); err != nil {
		return err
	}
	n, err := s.w.ExecResult(ctx, `DELETE FROM sp_database_sources WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n == 0 {
		return coded(CodeNotFound, "database not found: "+id)
	}
	return nil
}

func (s *sourceStore) SetQueryEnabled(ctx context.Context, id string, enabled bool) (Source, error) {
	if err := s.ready(); err != nil {
		return Source{}, err
	}
	n, err := s.w.ExecResult(ctx, `UPDATE sp_database_sources
		SET query_enabled = ?, updated_at = ? WHERE id = ?`,
		boolInt(enabled), s.now().UTC().UnixMilli(), id)
	if err != nil {
		return Source{}, err
	}
	if n == 0 {
		return Source{}, coded(CodeNotFound, "database not found: "+id)
	}
	return s.Get(ctx, id)
}

func (s *sourceStore) SetProbe(ctx context.Context, id string, ok bool, code string) error {
	if err := s.ready(); err != nil {
		return err
	}
	now := s.now().UTC().UnixMilli()
	var err error
	if ok {
		_, err = s.w.ExecResult(ctx, `UPDATE sp_database_sources
			SET last_ok_at = ?, last_error_code = '', updated_at = ? WHERE id = ?`, now, now, id)
	} else {
		_, err = s.w.ExecResult(ctx, `UPDATE sp_database_sources
			SET last_error_code = ?, updated_at = ? WHERE id = ?`, code, now, id)
	}
	return err
}

// SetManagement stores the explicit management gate. hasAdminSecret is only
// true for MySQL/Postgres; SQLite management has no credential file.
func (s *sourceStore) SetManagement(ctx context.Context, id string, enabled, hasAdminSecret bool) (Source, error) {
	if err := s.ready(); err != nil {
		return Source{}, err
	}
	adminRef := ""
	managedAt := int64(0)
	if enabled {
		managedAt = s.now().UTC().UnixMilli()
		if hasAdminSecret {
			adminRef = id + ".admin.dsn"
		}
	}
	n, err := s.w.ExecResult(ctx, `UPDATE sp_database_sources
		SET management_enabled = ?, admin_secret_ref = ?, managed_at = ?, updated_at = ?
		WHERE id = ?`,
		boolInt(enabled), adminRef, managedAt, s.now().UTC().UnixMilli(), id)
	if err != nil {
		return Source{}, err
	}
	if n == 0 {
		return Source{}, coded(CodeNotFound, "database not found: "+id)
	}
	return s.Get(ctx, id)
}

func scanSource(row interface{ Scan(...any) error }) (Source, error) {
	var v Source
	var queryEnabled, managementEnabled int
	var created, updated, lastOK, managedAt int64
	var secretRef, adminSecretRef string
	err := row.Scan(&v.ID, &v.Engine, &v.DisplayName, &v.DSNRedacted, &secretRef,
		&v.SQLitePath, &queryEnabled, &created, &updated, &lastOK, &v.LastErrorCode,
		&managementEnabled, &adminSecretRef, &managedAt)
	if err != nil {
		return Source{}, err
	}
	v.QueryEnabled = queryEnabled != 0
	v.ReadOnly = true
	v.HasSecret = secretRef != ""
	v.ManagementEnabled = managementEnabled != 0
	v.HasAdminSecret = adminSecretRef != ""
	if v.Engine != engineSQLite && v.DSNRedacted != "" {
		// The database name is not secret; expose it so import/delete prompts
		// can ask for exactly the target the credentials point at.
		if info, err := remoteDialInfo(v.Engine, v.DSNRedacted); err == nil {
			v.Database = info.Database
		}
	}
	v.CreatedAt = time.UnixMilli(created).UTC()
	v.UpdatedAt = time.UnixMilli(updated).UTC()
	if lastOK > 0 {
		v.LastOKAt = time.UnixMilli(lastOK).UTC()
	}
	if managedAt > 0 {
		v.ManagedAt = time.UnixMilli(managedAt).UTC()
	}
	return v, nil
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func timeToMilli(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UTC().UnixMilli()
}

func wrapStore(err error, op string) error {
	var codedErr interface{ Code() string }
	if errors.As(err, &codedErr) {
		return err
	}
	return coded(CodeInternal, fmt.Sprintf("%s: %v", op, err))
}
