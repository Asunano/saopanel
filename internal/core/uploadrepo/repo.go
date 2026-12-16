// Package uploadrepo is the agent-side persistence layer of a chunked upload
// session (migrations/node/0011_upload_sessions.sql).
//
// It stores the decisions that must survive between requests and nothing else:
// the resolved target, the declared size/hash, the write precondition captured
// when the panel approval was spent, the committed prefix of the staging file
// and the owner/audit identity. The bytes themselves live in the staging file;
// this package never reads or writes them.
//
// Two state transitions carry the concurrency contract:
//
//   - ClaimComplete moves open -> completing with one conditional UPDATE, so
//     two concurrent complete calls produce one winner and one ErrConflict.
//   - SetReceived advances received_bytes with received_bytes in the WHERE
//     clause, so two chunks cannot both append at the same offset.
//
// node_id is the id the Repo was built with. A node database belongs to exactly
// one agent, so a caller cannot choose it. Timestamps are INTEGER unix
// milliseconds, the representation every node table uses.
package uploadrepo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// State is the closed set of upload_sessions.state values. The schema has no
// CHECK constraint: the transition is validated here, where it is written.
type State string

const (
	// StateOpen accepts ordered chunks and can be completed or cancelled.
	StateOpen State = "open"
	// StateCompleting is the single-writer claim of a commit in progress.
	StateCompleting State = "completing"
	// StateDone keeps the committed result for one hour, so a complete whose
	// response was lost can be replayed without touching the target again.
	StateDone State = "done"
)

// Precondition is the write rule captured at init, applied again at complete.
type Precondition string

const (
	// PreconditionCreate means the target did not exist at init and must still
	// not exist at complete (If-None-Match: * semantics).
	PreconditionCreate Precondition = "create"
	// PreconditionOverwrite means the target existed at init and ExpectedETag
	// must still be its content etag at complete (If-Match semantics).
	PreconditionOverwrite Precondition = "overwrite"
)

// Typed failures. The API layer translates each into one stable code.
var (
	// ErrNotFound is an unknown session id, or one already committed/cancelled.
	ErrNotFound = errors.New("uploadrepo: not found")
	// ErrExpired is a session past expires_at. The caller removes it.
	ErrExpired = errors.New("uploadrepo: expired")
	// ErrConflict is a state transition that lost a race or targeted a session
	// in another state (a second complete, a chunk during complete).
	ErrConflict = errors.New("uploadrepo: state conflict")
	// ErrAlreadyDone is a complete of a session that already committed. The
	// returned Session carries the stored result_json for the replay.
	ErrAlreadyDone = errors.New("uploadrepo: already committed")
	// ErrQuota is a create the session count or staging-byte quota refuses.
	ErrQuota = errors.New("uploadrepo: quota exceeded")
)

// Session is one row. CreatedAt/UpdatedAt/ExpiresAt are UTC.
type Session struct {
	ID string
	// NodeID is the agent's own id; Create overwrites whatever the caller set.
	NodeID string
	Path   string
	Size   int64
	// SHA256 is empty when the client declared no hash.
	SHA256 string
	// Mode is the canonical octal string ("0644"); empty keeps the pipeline's
	// 0644 default.
	Mode string
	// Precondition and ExpectedETag are re-applied at complete.
	Precondition Precondition
	ExpectedETag string
	State        State
	// ChunkSize is fixed per session so a later constant change does not
	// reinterpret this session's chunk indexes.
	ChunkSize int64
	// ReceivedBytes is the committed prefix length; never a partial chunk.
	ReceivedBytes int64
	// ResultJSON is the stored FileWriteResult of a done session; empty while
	// the upload is open or completing.
	ResultJSON string
	// CompletedAt is when the commit succeeded; zero until state is done.
	CompletedAt time.Time
	TempPath    string
	Actor       string
	ApprovalID  string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	ExpiresAt   time.Time
}

// Limits is the create-time quota. MaxSessions counts open+completing rows and
// MaxBytes sums their declared sizes: a declared size reserves staging space
// before any byte arrives, which is what keeps N sessions from filling the disk
// together.
type Limits struct {
	MaxSessions int
	MaxBytes    int64
}

// Repo reads and writes upload_sessions through one database handle. The zero
// value is not usable. It is safe for concurrent use: every write is one
// statement or one transaction, and the node database is pinned to a single
// connection by store.OpenNode.
type Repo struct {
	db     *sql.DB
	nodeID string
	now    func() time.Time
}

// New builds a repository. nodeID is stamped on every row; nil now means
// time.Now.
func New(db *sql.DB, nodeID string, now func() time.Time) *Repo {
	if now == nil {
		now = time.Now
	}
	return &Repo{db: db, nodeID: nodeID, now: now}
}

// NodeID is the identity this repository stamps on writes.
func (r *Repo) NodeID() string { return r.nodeID }

// Create reserves one session. The quota check and the INSERT share a
// transaction, so two concurrent creates cannot both pass the count/sum gate.
func (r *Repo) Create(ctx context.Context, s Session, lim Limits) error {
	now := r.now().UTC()
	s.NodeID = r.nodeID
	s.CreatedAt, s.UpdatedAt = now, now
	if s.ExpiresAt.IsZero() {
		return errors.New("uploadrepo: expiry is required")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("uploadrepo: begin create: %w", err)
	}
	if err := r.reserve(ctx, tx, s.Size, lim); err != nil {
		_ = tx.Rollback()
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO upload_sessions
		(id, node_id, path, size, sha256, mode, precondition, expected_etag, state,
		 chunk_size, received_bytes, temp_path, actor, approval_id,
		 created_at, updated_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.NodeID, s.Path, s.Size, s.SHA256, s.Mode, string(s.Precondition),
		s.ExpectedETag, string(StateOpen), s.ChunkSize, s.TempPath, s.Actor,
		s.ApprovalID, now.UnixMilli(), now.UnixMilli(), s.ExpiresAt.UnixMilli())
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("uploadrepo: insert session: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("uploadrepo: commit create: %w", err)
	}
	return nil
}

// reserve applies the count/bytes quota inside the create transaction. The sum
// counts declared sizes, not bytes on disk, so a client cannot reserve a
// 16 GiB prefix with empty files.
func (r *Repo) reserve(ctx context.Context, tx *sql.Tx, size int64, lim Limits) error {
	var count int
	var used int64
	err := tx.QueryRowContext(ctx, `SELECT COUNT(1), COALESCE(SUM(size), 0)
		FROM upload_sessions WHERE node_id = ? AND state IN (?, ?)`,
		r.nodeID, string(StateOpen), string(StateCompleting)).Scan(&count, &used)
	if err != nil {
		return fmt.Errorf("uploadrepo: read quota: %w", err)
	}
	if lim.MaxSessions > 0 && count >= lim.MaxSessions {
		return fmt.Errorf("%w: %d sessions", ErrQuota, count)
	}
	if lim.MaxBytes > 0 && used+size > lim.MaxBytes {
		return fmt.Errorf("%w: %d of %d bytes reserved", ErrQuota, used, lim.MaxBytes)
	}
	return nil
}

// Get returns one session in any state.
func (r *Repo) Get(ctx context.Context, id string) (Session, error) {
	row := r.db.QueryRowContext(ctx, selectSession+` WHERE id = ?`, id)
	s, err := scanSession(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("uploadrepo: get session: %w", err)
	}
	return s, nil
}

// ClaimComplete moves open -> completing and returns the row. An expired
// session is ErrExpired, a session already completing (or gone) is ErrConflict
// or ErrNotFound. The caller owns the staging file after a successful claim.
const selectSession = `SELECT id, node_id, path, size, sha256, mode, precondition,
	expected_etag, state, result_json, completed_at, chunk_size, received_bytes,
	temp_path, actor, approval_id, created_at, updated_at, expires_at FROM upload_sessions`

// scanner is *sql.Row and *sql.Rows, so one scan function serves both.
type scanner interface{ Scan(dest ...any) error }

func scanSession(s scanner) (Session, error) {
	var (
		out                             Session
		precondition, state             string
		created, updated, expires, done int64
	)
	err := s.Scan(&out.ID, &out.NodeID, &out.Path, &out.Size, &out.SHA256, &out.Mode,
		&precondition, &out.ExpectedETag, &state, &out.ResultJSON, &done,
		&out.ChunkSize, &out.ReceivedBytes, &out.TempPath, &out.Actor,
		&out.ApprovalID, &created, &updated, &expires)
	if err != nil {
		return Session{}, err
	}
	out.Precondition = Precondition(precondition)
	out.State = State(state)
	out.CompletedAt = time.UnixMilli(done).UTC()
	out.CreatedAt = time.UnixMilli(created).UTC()
	out.UpdatedAt = time.UnixMilli(updated).UTC()
	out.ExpiresAt = time.UnixMilli(expires).UTC()
	return out, nil
}
