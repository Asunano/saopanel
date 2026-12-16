// Package attachments persists AI chat attachment metadata (P9-6, plan §3.7.5).
//
// The panel is the index, never the store: a row names the node and the absolute
// path the agent reported at init, and the bytes stay on that node under
// state/ai/attachments/<session>/<id>/. A chat turn therefore carries attachment
// ids, not base64, and the reachable content is whatever the node's file tools
// can read at that path.
//
// Two invariants matter here:
//   - the node is pinned at upload time; a turn on another node is refused,
//   - the row is only 'ready' after the agent verified the hash at complete, so
//     a half-uploaded file can never become model context.
package attachments

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// ErrNotFound is returned for an unknown attachment id.
var ErrNotFound = errors.New("ai attachment: not found")

// Statuses of one attachment row.
const (
	// StatusUploading means init bound the row but the chunks are not committed.
	StatusUploading = "uploading"
	// StatusReady means the agent verified the staged hash and moved the bytes
	// into original.bin.
	StatusReady = "ready"
)

// DefaultTTL is how long an attachment survives without being deleted. It is
// a disk-bound cleanup, not a conversation lifetime: the transcript may keep
// the reference after the file is gone, and the turn then reports it missing.
const DefaultTTL = 7 * 24 * time.Hour

// MaxSize bounds one attachment. It matches the agent's chunked-upload ceiling.
const MaxSize int64 = 8 << 30

// Attachment is one metadata row. Size and SHA256 describe the committed file,
// not the declared size at init.
type Attachment struct {
	ID          string `json:"id"`
	SessionID   string `json:"session_id"`
	NodeID      string `json:"node_id"`
	Filename    string `json:"filename"`
	Mime        string `json:"mime"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	StoragePath string `json:"storage_path"`
	Status      string `json:"status"`
	UploadID    string `json:"upload_id,omitempty"`
	CreatedBy   string `json:"created_by"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
	ExpiresAt   int64  `json:"expires_at"`
}

// SessionIDPattern is the attached conversation id alphabet. Chat sessions are
// "sess_" + 16 hex; anything else must not become an agent path segment.
var SessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// IDPattern is the attachment id alphabet.
var IDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// ValidSessionID reports whether id may be a path segment and a chat session.
func ValidSessionID(id string) bool { return SessionIDPattern.MatchString(id) }

// ValidID reports whether id may be an attachment path segment.
func ValidID(id string) bool { return IDPattern.MatchString(id) }

// Execer is the panel's single-write queue.
type Execer interface {
	Exec(ctx context.Context, query string, args ...any) error
}

// Store is the ai_attachments table.
type Store struct {
	db  *sql.DB
	w   Execer
	now func() time.Time
}

// New builds the store. A nil database returns an empty store whose reads are
// empty and whose writes fail loudly: the module reports 503 rather than
// pretending attachments work.
func New(db *sql.DB, w Execer, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, w: w, now: now}
}

// Ready reports whether the store has a database handle.
func (s *Store) Ready() bool { return s != nil && s.db != nil }

// Create inserts the row an init call just bound. The row starts in
// StatusUploading: nothing can read the file until complete proves its hash.
func (s *Store) Create(ctx context.Context, a Attachment) error {
	if s == nil || s.w == nil {
		return errors.New("ai attachment: write store unavailable")
	}
	if err := validate(a); err != nil {
		return err
	}
	now := s.now().UTC().UnixMilli()
	if a.CreatedAt == 0 {
		a.CreatedAt = now
	}
	a.UpdatedAt = now
	if a.Status == "" {
		a.Status = StatusUploading
	}
	return s.w.Exec(ctx, `INSERT INTO ai_attachments
		(id,session_id,node_id,filename,mime,size,sha256,storage_path,status,
		 upload_id,created_by,created_at,updated_at,expires_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		a.ID, a.SessionID, a.NodeID, a.Filename, a.Mime, a.Size, a.SHA256,
		a.StoragePath, a.Status, a.UploadID, a.CreatedBy,
		a.CreatedAt, a.UpdatedAt, a.ExpiresAt)
}

// Bind records the agent's answer to init: the absolute path and the upload
// session that will write it.
func (s *Store) Bind(ctx context.Context, id, path, uploadID string) error {
	if s == nil || s.w == nil {
		return errors.New("ai attachment: write store unavailable")
	}
	return s.w.Exec(ctx, `UPDATE ai_attachments
		SET storage_path=?, upload_id=?, updated_at=? WHERE id=?`,
		path, uploadID, s.now().UTC().UnixMilli(), id)
}

// Complete marks the row ready with the verified size and hash.
func (s *Store) Complete(ctx context.Context, id string, size int64, sha256 string) error {
	if s == nil || s.w == nil {
		return errors.New("ai attachment: write store unavailable")
	}
	return s.w.Exec(ctx, `UPDATE ai_attachments
		SET status=?, size=?, sha256=?, upload_id='', updated_at=? WHERE id=?`,
		StatusReady, size, strings.ToLower(strings.TrimSpace(sha256)),
		s.now().UTC().UnixMilli(), id)
}

// Get returns one row.
func (s *Store) Get(ctx context.Context, id string) (Attachment, error) {
	if s == nil || s.db == nil {
		return Attachment{}, ErrNotFound
	}
	row := s.db.QueryRowContext(ctx, selectColumns+` WHERE id=?`, id)
	return scanOne(row)
}

// ListBySession returns a conversation's attachments oldest first.
func (s *Store) ListBySession(ctx context.Context, sessionID string) ([]Attachment, error) {
	if s == nil || s.db == nil {
		return []Attachment{}, nil
	}
	rows, err := s.db.QueryContext(ctx,
		selectColumns+` WHERE session_id=? ORDER BY created_at, id`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAll(rows)
}

// Delete removes one row. The caller deletes the agent directory first: a row
// that outlives its file is a 404 on read, while a file without a row is
// invisible to the panel and would only be found by the TTL sweep.
func (s *Store) Delete(ctx context.Context, id string) error {
	if s == nil || s.w == nil {
		return errors.New("ai attachment: write store unavailable")
	}
	return s.w.Exec(ctx, `DELETE FROM ai_attachments WHERE id=?`, id)
}

// Expired returns the rows whose retention deadline passed, bounded by limit.
func (s *Store) Expired(ctx context.Context, limit int) ([]Attachment, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx,
		selectColumns+` WHERE expires_at>0 AND expires_at<=? ORDER BY expires_at LIMIT ?`,
		s.now().UTC().UnixMilli(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAll(rows)
}

// validate rejects a row that cannot be a safe agent path.
func validate(a Attachment) error {
	switch {
	case !ValidID(a.ID):
		return fmt.Errorf("ai attachment: invalid id %q", a.ID)
	case !ValidSessionID(a.SessionID):
		return fmt.Errorf("ai attachment: invalid session id %q", a.SessionID)
	case strings.TrimSpace(a.NodeID) == "":
		return errors.New("ai attachment: node_id is required")
	}
	return nil
}

const selectColumns = `SELECT id,session_id,node_id,filename,mime,size,sha256,
	storage_path,status,upload_id,created_by,created_at,updated_at,expires_at
	FROM ai_attachments`

type scanner interface{ Scan(...any) error }

func scanOne(row scanner) (Attachment, error) {
	var a Attachment
	err := row.Scan(&a.ID, &a.SessionID, &a.NodeID, &a.Filename, &a.Mime, &a.Size,
		&a.SHA256, &a.StoragePath, &a.Status, &a.UploadID, &a.CreatedBy,
		&a.CreatedAt, &a.UpdatedAt, &a.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Attachment{}, ErrNotFound
	}
	return a, err
}

func scanAll(rows *sql.Rows) ([]Attachment, error) {
	out := []Attachment{}
	for rows.Next() {
		a, err := scanOne(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
