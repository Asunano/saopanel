package databaserepo

// sp_database_backups: the catalogue of SQL dumps. A row is metadata for an
// archive under the agent's backup directory; the bytes are never in the
// database, and `path` is the agent-local path once the dump job has written it
// (empty while the row is only queued).
//
// A row is either one schema's dump (Scope=BackupScopeDatabase, DatabaseID set)
// or a full-instance dump of one server (Scope=BackupScopeInstance, ServerID
// set, DatabaseID empty). The server column exists on both so an instance list
// and a schema list never have to join back through sp_databases; a backup taken
// before migration 0043 has its server backfilled from its schema.
//
// There is no resource_version: a dump is content plus a state, and the write
// precondition for backup actions is the parent server's If-Match, not a
// counter on the dump row (agent-api §7.7). A backup is not soft-deleted here;
// DeleteBackup removes the catalogue row, and removing the file is the caller's
// step (the file outlives the row if that step fails, which is the safe order).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// BackupState is where a dump is in its lifecycle. The strings are the panel's
// names so a migrated row reads the same; the transition rules belong to the
// dump/restore service, and this repository records the state it is given.
type BackupState string

const (
	// BackupQueued is a row whose job has not started yet.
	BackupQueued BackupState = "queued"
	// BackupRunning is a dump (or restore source) in progress.
	BackupRunning BackupState = "running"
	// BackupReady is a complete archive that can be downloaded or restored.
	BackupReady BackupState = "ready"
	// BackupFailed ended with an error; the row stays as the record of it.
	BackupFailed BackupState = "failed"
	// BackupCanceled was stopped before it finished.
	BackupCanceled BackupState = "canceled"
	// BackupMissing is a ready row whose file is gone; the catalogue is the
	// only evidence it ever existed.
	BackupMissing BackupState = "missing"
)

// Valid reports whether s is a documented state. The column has no CHECK
// constraint, so this is the only place the closed set is enforced.
func (s BackupState) Valid() bool {
	switch s {
	case BackupQueued, BackupRunning, BackupReady, BackupFailed, BackupCanceled, BackupMissing:
		return true
	default:
		return false
	}
}

// BackupScope says what an archive covers: one schema or a whole instance.
type BackupScope string

const (
	// BackupScopeDatabase is one schema's dump; DatabaseID names it.
	BackupScopeDatabase BackupScope = "database"
	// BackupScopeInstance is a full-instance dump (mysqldump --all-databases,
	// pg_dumpall); DatabaseID is empty and ServerID names the instance.
	BackupScopeInstance BackupScope = "instance"
)

// Valid reports whether s is a documented scope. The column has no CHECK
// constraint, so this is the only place the closed set is enforced.
func (s BackupScope) Valid() bool {
	return s == BackupScopeDatabase || s == BackupScopeInstance
}

// Backup is one sp_database_backups row.
//
// NodeID is deliberately absent (repository-owned). There is no
// ResourceVersion: see the package comment. Path is the archive the row will
// describe; a queued row may leave it empty because the dump job derives the
// file name from the id, and SetBackupArtifact records it once the bytes exist.
// SizeBytes and SHA256 describe a finished archive, never a file still being
// written.
type Backup struct {
	ID         string
	ServerID   string
	DatabaseID string
	Name       string
	Path       string
	SizeBytes  int64
	SHA256     string
	State      BackupState
	Scope      BackupScope
	CreatedAt  time.Time
}

// backupColumns is the SELECT list of one row, node_id excluded on purpose:
// Backup does not expose ownership. scanBackup must match this list.
const backupColumns = `id, server_id, database_id, name, path, size_bytes, sha256,
	state, scope, created_at`

// scanBackup reads one row in backupColumns order.
func scanBackup(row scanner) (Backup, error) {
	var (
		b       Backup
		state   string
		scope   string
		created int64
	)
	if err := row.Scan(&b.ID, &b.ServerID, &b.DatabaseID, &b.Name, &b.Path, &b.SizeBytes,
		&b.SHA256, &state, &scope, &created); err != nil {
		return Backup{}, err
	}
	b.State = BackupState(state)
	b.Scope = BackupScope(scope)
	b.CreatedAt = millis(created)
	return b, nil
}

// getBackup is the shared read. Both handles it is used with (the pool and a
// transaction) satisfy queryer.
func getBackup(ctx context.Context, q queryer, id string) (Backup, error) {
	b, err := scanBackup(q.QueryRowContext(ctx,
		`SELECT `+backupColumns+` FROM sp_database_backups WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Backup{}, fmt.Errorf("database backup %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Backup{}, fmt.Errorf("get database backup %s: %w", id, err)
	}
	return b, nil
}

// GetBackup returns one catalogue row or wraps ErrNotFound.
func (r *Repo) GetBackup(ctx context.Context, id string) (Backup, error) {
	return getBackup(ctx, r.db, id)
}

// ListBackups returns one schema's dumps, newest first with the id as the stable
// tie-break. The result is never nil, so an empty list encodes as [].
func (r *Repo) ListBackups(ctx context.Context, databaseID string) ([]Backup, error) {
	databaseID = strings.TrimSpace(databaseID)
	if databaseID == "" {
		return nil, errors.New("databaserepo: list backups: database id is required")
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+backupColumns+` FROM sp_database_backups
		  WHERE database_id = ? AND scope = ? ORDER BY created_at DESC, id DESC`,
		databaseID, string(BackupScopeDatabase))
	if err != nil {
		return nil, fmt.Errorf("list backups of %s: %w", databaseID, err)
	}
	defer rows.Close()

	out := make([]Backup, 0, 8)
	for rows.Next() {
		b, err := scanBackup(rows)
		if err != nil {
			return nil, fmt.Errorf("list backups of %s: %w", databaseID, err)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list backups of %s: %w", databaseID, err)
	}
	return out, nil
}

// ListInstanceBackups returns one server's full-instance dumps, newest first.
// It is a separate list rather than a filter on ListBackups: an instance row has
// no database id, so a schema list must never pick it up.
func (r *Repo) ListInstanceBackups(ctx context.Context, serverID string) ([]Backup, error) {
	serverID = strings.TrimSpace(serverID)
	if serverID == "" {
		return nil, errors.New("databaserepo: list instance backups: server id is required")
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+backupColumns+` FROM sp_database_backups
		  WHERE server_id = ? AND scope = ? ORDER BY created_at DESC, id DESC`,
		serverID, string(BackupScopeInstance))
	if err != nil {
		return nil, fmt.Errorf("list instance backups of %s: %w", serverID, err)
	}
	defer rows.Close()

	out := make([]Backup, 0, 8)
	for rows.Next() {
		b, err := scanBackup(rows)
		if err != nil {
			return nil, fmt.Errorf("list instance backups of %s: %w", serverID, err)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list instance backups of %s: %w", serverID, err)
	}
	return out, nil
}

// CreateBackup inserts one catalogue row and returns the stored row.
//
// Repository-owned fields: node_id and CreatedAt. ID, database id and name are
// required; path may be empty for a queued row whose executor has not built the
// archive yet, and SetBackupArtifact is the later writer of path, size and
// hash. An empty state becomes queued, which is what "inserted and not
// started" means. Negative sizes are refused: they cannot describe a file.
//
// A duplicate id is ErrExists. The row does not prove the schema exists (no
// foreign key, by design): the service layer resolves it first.
func (r *Repo) CreateBackup(ctx context.Context, b Backup) (Backup, error) {
	b, err := normalizeBackup(b)
	if err != nil {
		return Backup{}, err
	}
	if b.State == "" {
		b.State = BackupQueued
	}
	if !b.Scope.Valid() {
		b.Scope = BackupScopeDatabase
	}
	if !b.State.Valid() {
		return Backup{}, fmt.Errorf(
			"databaserepo: database backup %s: state %q is not a backup state", b.ID, b.State)
	}
	now := r.nowMillis()
	b.CreatedAt = millis(now)

	_, err = r.db.ExecContext(ctx, `INSERT INTO sp_database_backups
			(id, node_id, server_id, database_id, name, path, size_bytes, sha256,
			 state, scope, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		b.ID, r.nodeID, b.ServerID, b.DatabaseID, b.Name, b.Path, b.SizeBytes, b.SHA256,
		string(b.State), string(b.Scope), now)
	if err != nil {
		return Backup{}, fmt.Errorf("create database backup %s: %w",
			b.ID, classifyWrite(err))
	}
	return b, nil
}

// SetBackupArtifact records the finished archive: the path the dump wrote, its
// byte size and the SHA-256 of its contents. It is the later half of a queued
// row (CreateBackup may store no path) and touches no state; the caller moves
// the row to ready after this succeeds. There is no resource_version to bump.
// An unknown row is ErrNotFound, so a job whose catalogue row was deleted
// learns it is gone.
func (r *Repo) SetBackupArtifact(ctx context.Context, id, path string, size int64, sha256 string) error {
	id = strings.TrimSpace(id)
	if err := validID("database backup", id); err != nil {
		return err
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return fmt.Errorf("databaserepo: database backup %s: artifact path is required", id)
	}
	if size < 0 {
		return fmt.Errorf("databaserepo: database backup %s: size %d is negative", id, size)
	}
	return execOne(ctx, r.db, "set database backup artifact", id,
		`UPDATE sp_database_backups
		    SET path = ?, size_bytes = ?, sha256 = ?
		  WHERE id = ?`, path, size, strings.TrimSpace(sha256), id)
}

// SetBackupState records one lifecycle transition. It does not touch the size,
// hash or path: those describe the artifact, and SetBackupArtifact writes them.
// An unknown row is ErrNotFound, so a job that reports into a deleted row
// learns it is gone instead of silently updating nothing.
func (r *Repo) SetBackupState(ctx context.Context, id string, state BackupState) error {
	id = strings.TrimSpace(id)
	if err := validID("database backup", id); err != nil {
		return err
	}
	if !state.Valid() {
		return fmt.Errorf("databaserepo: database backup %s: state %q is not a backup state", id, state)
	}
	return execOne(ctx, r.db, "set database backup state", id,
		`UPDATE sp_database_backups SET state = ? WHERE id = ?`, string(state), id)
}

// DeleteBackup removes the catalogue row, not the archive. Removing the file is
// the caller's step, in that order: a row that outlives its file is recoverable,
// a file that outlives its row is litter. A repeated DELETE is ErrNotFound so
// the API can answer 404.
func (r *Repo) DeleteBackup(ctx context.Context, id string) error {
	if err := validID("database backup", strings.TrimSpace(id)); err != nil {
		return err
	}
	return execOne(ctx, r.db, "delete database backup", id,
		`DELETE FROM sp_database_backups WHERE id = ?`, id)
}

// normalizeBackup trims the textual fields and enforces what a row must say.
func normalizeBackup(b Backup) (Backup, error) {
	b.ID = strings.TrimSpace(b.ID)
	if err := validID("database backup", b.ID); err != nil {
		return Backup{}, err
	}
	b.ServerID = strings.TrimSpace(b.ServerID)
	b.DatabaseID = strings.TrimSpace(b.DatabaseID)
	if b.Scope == "" {
		b.Scope = BackupScopeDatabase
	}
	if !b.Scope.Valid() {
		return Backup{}, fmt.Errorf(
			"databaserepo: database backup %s: scope %q is not a backup scope", b.ID, b.Scope)
	}
	switch b.Scope {
	case BackupScopeDatabase:
		if b.DatabaseID == "" {
			return Backup{}, fmt.Errorf(
				"databaserepo: database backup %s: database id is required", b.ID)
		}
	case BackupScopeInstance:
		if b.DatabaseID != "" {
			return Backup{}, fmt.Errorf(
				"databaserepo: database backup %s: an instance backup has no database id", b.ID)
		}
		if b.ServerID == "" {
			return Backup{}, fmt.Errorf(
				"databaserepo: database backup %s: server id is required for an instance backup", b.ID)
		}
	}
	b.Name = strings.TrimSpace(b.Name)
	if err := requireName("database backup", b.ID, "name", b.Name); err != nil {
		return Backup{}, err
	}
	b.Path = strings.TrimSpace(b.Path)
	if b.SizeBytes < 0 {
		return Backup{}, fmt.Errorf(
			"databaserepo: database backup %s: size %d is negative", b.ID, b.SizeBytes)
	}
	b.SHA256 = strings.TrimSpace(b.SHA256)
	return b, nil
}
