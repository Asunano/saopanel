package siterepo

// sp_site_backups: the backup catalogue of one site. A row is metadata for an
// archive under state/backups/<site>/<id>.*; the bytes are never in the
// database and `path` is the agent-local absolute path. Restoring an archive is
// the backup service's job; this file only records rows and moves their state.
//
// The four hashes cover four different things (archive bytes, included conf,
// file tree manifest, site row snapshot) and none is redundant. state is the
// backup job's state (creating, ready, error, deleted); the state machine
// belongs to the caller, so this repository records the state it is given and
// only special-cases "deleted" for DeleteBackup, which is a soft retirement.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Backup states. The caller decides transitions; these are the names the
// read surface already documents.
const (
	BackupCreating = "creating"
	BackupReady    = "ready"
	BackupError    = "error"
	BackupDeleted  = "deleted"
)

// Backup is one catalog entry, with the captured site row.
type Backup struct {
	ID           string
	SiteID       string
	NodeID       string
	State        string
	Path         string
	SiteJSON     string
	Conf         string
	SizeBytes    int64
	SHA256       string
	ConfigSHA256 string
	FilesSHA256  string
	FilesCount   int64
	DBIncluded   bool
	JobID        string
	Message      string
	Actor        string
	Tool         string
	ApprovalID   string
	CreatedAt    time.Time
	FinishedAt   *time.Time
	DeletedAt    *time.Time
}

const backupColumns = `id, site_id, node_id, state, path, site_json, conf,
	size_bytes, sha256, config_sha256, files_sha256, files_count, db_included,
	job_id, message, actor, tool, approval_id, created_at, finished_at, deleted_at`

// InsertBackup records a backup before its work starts.
//
// id and site id are required; an empty state becomes creating, which is what
// an inserted-and-not-yet-finished row means. node_id is the repository's,
// whatever the caller put in the struct. A duplicate id is ErrExists.
func (r *Repo) InsertBackup(ctx context.Context, b Backup) error {
	if b.ID == "" || b.SiteID == "" {
		return errors.New("siterepo: insert backup: id and site id are required")
	}
	if b.State == "" {
		b.State = BackupCreating
	}
	if b.SiteJSON == "" {
		b.SiteJSON = "{}"
	}
	created := r.nowMillis()
	if !b.CreatedAt.IsZero() {
		created = b.CreatedAt.UTC().UnixMilli()
	}

	_, err := r.db.ExecContext(ctx, `INSERT INTO sp_site_backups (`+backupColumns+`)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		b.ID, b.SiteID, r.nodeID, b.State, b.Path, b.SiteJSON, b.Conf,
		b.SizeBytes, b.SHA256, b.ConfigSHA256, b.FilesSHA256, b.FilesCount,
		boolInt(b.DBIncluded), b.JobID, b.Message, b.Actor, b.Tool,
		nullText(b.ApprovalID), created, nullTime(b.FinishedAt), nullTime(b.DeletedAt))
	if err != nil {
		return fmt.Errorf("insert backup %s: %w", b.ID, classifyWrite(err))
	}
	return nil
}

// GetBackup returns one catalogue row. A soft-deleted row is still returned:
// the row is the only proof the archive existed.
func (r *Repo) GetBackup(ctx context.Context, id string) (Backup, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+backupColumns+` FROM sp_site_backups WHERE id = ?`, id)
	b, err := scanBackup(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Backup{}, fmt.Errorf("backup %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Backup{}, fmt.Errorf("get backup %s: %w", id, err)
	}
	return b, nil
}

// ListBackups returns one site's catalogue newest first, payload included. The
// worker needs the captured conf and site snapshot to restore; a list page maps
// only the columns it shows.
func (r *Repo) ListBackups(ctx context.Context, siteID string) ([]Backup, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+backupColumns+` FROM sp_site_backups
		  WHERE site_id = ? ORDER BY created_at DESC, id DESC`, siteID)
	if err != nil {
		return nil, fmt.Errorf("list backups of %s: %w", siteID, err)
	}
	defer rows.Close()

	out := make([]Backup, 0, 8)
	for rows.Next() {
		b, err := scanBackup(rows)
		if err != nil {
			return nil, fmt.Errorf("list backups of %s: %w", siteID, err)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list backups of %s: %w", siteID, err)
	}
	return out, nil
}

// UpdateBackupState records a state transition and the message that goes with
// it. The caller owns the state machine: the repository does not reject an
// illegal transition, because the rules are the backup service's and encoding
// them twice is how the two drift apart.
//
// finishedAt may be nil, which leaves the column alone; a row that is created
// and updated several times must not acquire a completion time it never had.
func (r *Repo) UpdateBackupState(ctx context.Context, id, state, message string, finishedAt *time.Time) error {
	if state == "" {
		return errors.New("siterepo: update backup state: state is required")
	}

	var (
		res sql.Result
		err error
	)
	if finishedAt == nil || finishedAt.IsZero() {
		res, err = r.db.ExecContext(ctx,
			`UPDATE sp_site_backups SET state = ?, message = ? WHERE id = ?`,
			state, message, id)
	} else {
		res, err = r.db.ExecContext(ctx,
			`UPDATE sp_site_backups SET state = ?, message = ?, finished_at = ? WHERE id = ?`,
			state, message, finishedAt.UTC().UnixMilli(), id)
	}
	if err != nil {
		return fmt.Errorf("update backup %s state: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("update backup %s state: %w", id, err)
	}
	if n == 0 {
		return fmt.Errorf("update backup %s state: %w", id, ErrNotFound)
	}
	return nil
}

// DeleteBackup retires one catalogue row: state becomes deleted and deleted_at
// is stamped, because the archive on disk may outlive the request and the row
// is the record that it existed. Removing the archive file is the caller's
// job. Deleting a row that is already retired is ErrNotFound, the same answer
// the API gives for a resource that is already gone.
func (r *Repo) DeleteBackup(ctx context.Context, id string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE sp_site_backups SET state = ?, deleted_at = ?
		  WHERE id = ? AND deleted_at IS NULL`, BackupDeleted, r.nowMillis(), id)
	if err != nil {
		return fmt.Errorf("delete backup %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete backup %s: %w", id, err)
	}
	if n == 0 {
		return fmt.Errorf("delete backup %s: %w", id, ErrNotFound)
	}
	return nil
}

func scanBackup(sc scanner) (Backup, error) {
	var (
		b                 Backup
		dbIncluded        int
		job, approval     sql.NullString
		created           int64
		finished, deleted sql.NullInt64
	)
	if err := sc.Scan(&b.ID, &b.SiteID, &b.NodeID, &b.State, &b.Path,
		&b.SiteJSON, &b.Conf, &b.SizeBytes, &b.SHA256, &b.ConfigSHA256,
		&b.FilesSHA256, &b.FilesCount, &dbIncluded, &job, &b.Message,
		&b.Actor, &b.Tool, &approval, &created, &finished, &deleted); err != nil {
		return Backup{}, err
	}
	b.DBIncluded = dbIncluded != 0
	b.JobID = job.String
	b.ApprovalID = approval.String
	b.CreatedAt = millis(created)
	b.FinishedAt = timeOrNil(finished)
	b.DeletedAt = timeOrNil(deleted)
	return b, nil
}
