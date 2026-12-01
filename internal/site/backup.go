package site

// The backup catalog. The archive is the artifact; this table is the panel's
// index of it. The site row captured at backup time lives in site_json, which
// is what makes a restore exact and a clone possible without guessing the old
// shape from today's row.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Backup states. A backup is immutable once ready; deleting it only retires
// the catalog row and the archive, never rewrites its bytes.
const (
	BackupCreating = "creating"
	BackupReady    = "ready"
	BackupFailed   = "failed"
	BackupDeleted  = "deleted"
)

// ErrBackupNotFound is returned for an unknown backup id.
var ErrBackupNotFound = errors.New("backup not found")

// Backup is one catalog entry, with the captured site row.
type Backup struct {
	ID             string
	SiteID         string
	Node           string
	State          string
	Path           string
	SiteJSON       string
	Conf           string
	SizeBytes      int64
	SHA256         string
	ConfigSHA256   string
	FilesSHA256    string
	FilesCount     int64
	DBIncluded     bool
	JobID          string
	Message        string
	Actor          string
	Tool           string
	ApprovalID     string
	CreatedAt      time.Time
	FinishedAt     *time.Time
	DeletedAt      *time.Time
	RemoteKey      string
	RemoteProvider string
	UploadedAt     *time.Time
	RemoteError    string
}

// BackupDatabase is one dump listed in a site backup's manifest. The archive
// remains the authority; this is the list-page projection of it.
type BackupDatabase struct {
	ServerID     string    `json:"server_id"`
	DatabaseName string    `json:"database_name"`
	Engine       string    `json:"engine"`
	Tool         string    `json:"tool,omitempty"`
	Charset      string    `json:"charset,omitempty"`
	SizeBytes    int64     `json:"size_bytes"`
	SHA256       string    `json:"sha256"`
	CreatedAt    time.Time `json:"created_at"`
}

// BackupMeta is what the list and detail page need; the captured site JSON and
// the absolute path stay inside the panel.
type BackupMeta struct {
	ID             string           `json:"id"`
	SiteID         string           `json:"site_id"`
	Node           string           `json:"node"`
	State          string           `json:"state"`
	SizeBytes      int64            `json:"size_bytes"`
	SHA256         string           `json:"sha256"`
	ConfigSHA256   string           `json:"config_sha256"`
	FilesSHA256    string           `json:"files_sha256"`
	FilesCount     int64            `json:"files_count"`
	DBIncluded     bool             `json:"db_included"`
	DatabaseBytes  int64            `json:"database_bytes,omitempty"`
	Databases      []BackupDatabase `json:"databases,omitempty"`
	JobID          string           `json:"job_id,omitempty"`
	Message        string           `json:"message,omitempty"`
	Actor          string           `json:"actor"`
	Tool           string           `json:"tool"`
	ApprovalID     string           `json:"approval_id,omitempty"`
	CreatedAt      time.Time        `json:"created_at"`
	FinishedAt     *time.Time       `json:"finished_at,omitempty"`
	DeletedAt      *time.Time       `json:"deleted_at,omitempty"`
	RemoteProvider string           `json:"remote_provider,omitempty"`
	UploadedAt     *time.Time       `json:"uploaded_at,omitempty"`
	RemoteError    string           `json:"remote_error,omitempty"`
	RemoteKey      string           `json:"-"`
	Path           string           `json:"-"`
}

// Meta drops the captured row and the host path.
func (b Backup) Meta() BackupMeta {
	return BackupMeta{
		ID: b.ID, SiteID: b.SiteID, Node: b.Node, State: b.State,
		SizeBytes: b.SizeBytes, SHA256: b.SHA256,
		ConfigSHA256: b.ConfigSHA256, FilesSHA256: b.FilesSHA256,
		FilesCount: b.FilesCount, DBIncluded: b.DBIncluded,
		JobID: b.JobID, Message: b.Message, Actor: b.Actor, Tool: b.Tool,
		ApprovalID: b.ApprovalID, CreatedAt: b.CreatedAt,
		FinishedAt: b.FinishedAt, DeletedAt: b.DeletedAt,
		RemoteProvider: b.RemoteProvider, UploadedAt: b.UploadedAt,
		RemoteError: b.RemoteError, RemoteKey: b.RemoteKey, Path: b.Path,
	}
}

const backupColumns = `id, site_id, node, state, path, site_json, conf, size_bytes,
	sha256, config_sha256, files_sha256, files_count, db_included, job_id,
	message, actor, tool, approval_id, created_at, finished_at, deleted_at,
	remote_key, remote_provider, uploaded_at, remote_error`

// InsertBackup records a backup before its job starts.
func (s *Store) InsertBackup(ctx context.Context, b Backup) error {
	if b.ID == "" || b.SiteID == "" {
		return fmt.Errorf("insert backup: id and site id are required")
	}
	if b.State == "" {
		b.State = BackupCreating
	}
	if b.Node == "" {
		b.Node = "local"
	}
	if b.CreatedAt.IsZero() {
		b.CreatedAt = s.now().UTC()
	}
	return s.w.Exec(ctx, `INSERT INTO sp_site_backups (`+backupColumns+`)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		b.ID, b.SiteID, b.Node, b.State, b.Path, b.SiteJSON, b.Conf, b.SizeBytes,
		b.SHA256, b.ConfigSHA256, b.FilesSHA256, b.FilesCount, b.DBIncluded,
		nullString(b.JobID), b.Message, b.Actor, b.Tool, nullString(b.ApprovalID),
		b.CreatedAt.UnixMilli(), nullTime(b.FinishedAt), nullTime(b.DeletedAt),
		b.RemoteKey, b.RemoteProvider, nullTime(b.UploadedAt), b.RemoteError)
}

// GetBackup reads one catalog entry, including the captured site row.
func (s *Store) GetBackup(ctx context.Context, id string) (Backup, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+backupColumns+`
		FROM sp_site_backups WHERE id = ?`, id)
	b, err := scanBackup(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Backup{}, ErrBackupNotFound
	}
	return b, err
}

// ListBackups returns a site's backups, newest first. A deleted row is kept as
// the audit record but is not part of the working list.
func (s *Store) ListBackups(ctx context.Context, siteID string) ([]BackupMeta, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+backupColumns+`
		FROM sp_site_backups
		WHERE site_id = ? AND state != ?
		ORDER BY created_at DESC`, siteID, BackupDeleted)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]BackupMeta, 0, 8)
	for rows.Next() {
		b, err := scanBackup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b.Meta())
	}
	return out, rows.Err()
}

// SetBackupJob records the queue id once Submit returns.
func (s *Store) SetBackupJob(ctx context.Context, id, jobID string) error {
	return s.w.Exec(ctx, `UPDATE sp_site_backups SET job_id = ? WHERE id = ?`, jobID, id)
}

// MarkBackupReady stores the facts the child wrote in its sidecar.
func (s *Store) MarkBackupReady(ctx context.Context, id string, size int64, sha, configSHA, filesSHA string, files int64, now time.Time) error {
	return s.w.Exec(ctx, `UPDATE sp_site_backups
		SET state=?, size_bytes=?, sha256=?, config_sha256=?, files_sha256=?,
		    files_count=?, message='', finished_at=?
		WHERE id=?`,
		BackupReady, size, sha, configSHA, filesSHA, files, now.UnixMilli(), id)
}

// SetBackupDBIncluded keeps the catalog flag consistent with the sidecar. The
// dump list itself stays in the manifest; this column only lets a list query
// know that a sidecar read is worthwhile.
func (s *Store) SetBackupDBIncluded(ctx context.Context, id string, included bool) error {
	value := 0
	if included {
		value = 1
	}
	return s.w.Exec(ctx, `UPDATE sp_site_backups SET db_included=? WHERE id=?`, value, id)
}

// MarkBackupFailed records a terminal failure. The archive may or may not
// exist; the message is the only thing the operator needs to act on.
func (s *Store) MarkBackupFailed(ctx context.Context, id, msg string, now time.Time) error {
	return s.w.Exec(ctx, `UPDATE sp_site_backups
		SET state=?, message=?, finished_at=? WHERE id=?`,
		BackupFailed, msg, now.UnixMilli(), id)
}

// MarkBackupDeleted retires one row. The archive is removed by the caller;
// keeping the row makes the deletion auditable.
func (s *Store) MarkBackupDeleted(ctx context.Context, id string, now time.Time) error {
	return s.w.Exec(ctx, `UPDATE sp_site_backups
		SET state=?, deleted_at=?, finished_at=COALESCE(finished_at, ?) WHERE id=?`,
		BackupDeleted, now.UnixMilli(), now.UnixMilli(), id)
}

// MarkBackupUploaded records a successful remote copy. The key is provider
// relative and contains no credential.
func (s *Store) MarkBackupUploaded(ctx context.Context, id, provider, key string, now time.Time) error {
	return s.w.Exec(ctx, `UPDATE sp_site_backups
		SET remote_provider=?, remote_key=?, uploaded_at=?, remote_error=''
		WHERE id=?`, provider, key, now.UnixMilli(), id)
}

// MarkBackupRemoteError keeps the local archive ready; remote_error is only a
// retry hint and must not turn a successful backup into a failed one.
func (s *Store) MarkBackupRemoteError(ctx context.Context, id, message string) error {
	return s.w.Exec(ctx, `UPDATE sp_site_backups SET remote_error=? WHERE id=?`, message, id)
}

// ReadyBackups returns the ready rows a retention pass may consider.
func (s *Store) ReadyBackups(ctx context.Context, siteID string) ([]BackupMeta, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+backupColumns+`
		FROM sp_site_backups
		WHERE site_id=? AND state=? ORDER BY created_at DESC`, siteID, BackupReady)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]BackupMeta, 0, 8)
	for rows.Next() {
		b, err := scanBackup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b.Meta())
	}
	return out, rows.Err()
}

func scanBackup(row interface{ Scan(...any) error }) (Backup, error) {
	var b Backup
	var dbIncluded int
	var created int64
	var finished, deleted sql.NullInt64
	var jobID, approval, remoteKey, remoteProvider, remoteError sql.NullString
	var uploaded sql.NullInt64
	err := row.Scan(&b.ID, &b.SiteID, &b.Node, &b.State, &b.Path, &b.SiteJSON, &b.Conf,
		&b.SizeBytes, &b.SHA256, &b.ConfigSHA256, &b.FilesSHA256, &b.FilesCount,
		&dbIncluded, &jobID, &b.Message, &b.Actor, &b.Tool, &approval,
		&created, &finished, &deleted, &remoteKey, &remoteProvider, &uploaded, &remoteError)
	if err != nil {
		return Backup{}, err
	}
	b.DBIncluded = dbIncluded != 0
	b.JobID = jobID.String
	b.ApprovalID = approval.String
	b.RemoteKey = remoteKey.String
	b.RemoteProvider = remoteProvider.String
	b.RemoteError = remoteError.String
	b.CreatedAt = time.UnixMilli(created).UTC()
	if finished.Valid {
		v := time.UnixMilli(finished.Int64).UTC()
		b.FinishedAt = &v
	}
	if deleted.Valid {
		v := time.UnixMilli(deleted.Int64).UTC()
		b.DeletedAt = &v
	}
	if uploaded.Valid {
		v := time.UnixMilli(uploaded.Int64).UTC()
		b.UploadedAt = &v
	}
	return b, nil
}
