// Package docs stores structured project memory for the assistant.
//
// A document is a goal plus an append-only step trail, not a vector index and
// not a second chat transcript. The board reads the same rows the model writes,
// so "上次做到哪了" has one answer for both.
package docs

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrNotFound = errors.New("ai docs: document not found")

// Status is the board column.
type Status string

const (
	Active  Status = "active"
	Blocked Status = "blocked"
	Done    Status = "done"
)

// Step is one completed (or attempted) action. DurationMS is measured by the
// caller; the store never invents timing.
type Step struct {
	At         int64  `json:"at"`
	Title      string `json:"title"`
	Result     string `json:"result,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
}

// Doc is one project document.
type Doc struct {
	ID        string `json:"id"`
	NodeID    string `json:"node_id"`
	SiteID    string `json:"site_id"`
	Title     string `json:"title"`
	Goal      string `json:"goal"`
	Steps     []Step `json:"steps"`
	Status    Status `json:"status"`
	Blockers  string `json:"blockers"`
	ConvID    string `json:"conv_id"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// Filter narrows the board. Empty fields mean "any".
type Filter struct {
	NodeID string
	SiteID string
	Status Status
	Limit  int
}

// CreateInput is the POST body / docs.write payload before step appends.
type CreateInput struct {
	NodeID   string
	SiteID   string
	Title    string
	Goal     string
	Status   Status
	Blockers string
	ConvID   string
	Step     *Step
}

// Patch is a partial update. Pointers keep "omitted" distinct from "empty".
type Patch struct {
	NodeID   *string
	SiteID   *string
	Title    *string
	Goal     *string
	Status   *Status
	Blockers *string
	ConvID   *string
	Step     *Step
}

// Execer is the panel's single-write queue.
type Execer interface {
	Exec(ctx context.Context, query string, args ...any) error
}

// Store owns sp_ai_docs.
type Store struct {
	db  *sql.DB
	w   Execer
	now func() time.Time
}

// New requires a database; a nil writer makes writes fail with a typed error
// instead of silently bypassing the panel's single-writer contract.
func New(db *sql.DB, w Execer, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, w: w, now: now}
}

// Create inserts a new document and optionally its first step.
func (s *Store) Create(ctx context.Context, in CreateInput) (Doc, error) {
	if err := validateCreate(in); err != nil {
		return Doc{}, err
	}
	if s.w == nil {
		return Doc{}, errors.New("ai docs: write store unavailable")
	}
	id, err := newID()
	if err != nil {
		return Doc{}, err
	}
	now := s.now().UTC().UnixMilli()
	d := Doc{
		ID: id, NodeID: strings.TrimSpace(in.NodeID), SiteID: strings.TrimSpace(in.SiteID),
		Title: strings.TrimSpace(in.Title), Goal: strings.TrimSpace(in.Goal),
		Status: statusOr(in.Status), Blockers: strings.TrimSpace(in.Blockers),
		ConvID: strings.TrimSpace(in.ConvID), CreatedAt: now, UpdatedAt: now,
	}
	if in.Step != nil {
		if err := validateStep(*in.Step); err != nil {
			return Doc{}, err
		}
		step := normalizeStep(*in.Step, now)
		d.Steps = []Step{step}
	}
	raw, err := json.Marshal(d.Steps)
	if err != nil {
		return Doc{}, err
	}
	if err := s.w.Exec(ctx, `INSERT INTO sp_ai_docs
		(id,node_id,site_id,title,goal,steps_json,status,blockers,conv_id,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		d.ID, d.NodeID, d.SiteID, d.Title, d.Goal, string(raw), string(d.Status),
		d.Blockers, d.ConvID, d.CreatedAt, d.UpdatedAt); err != nil {
		return Doc{}, fmt.Errorf("ai docs: insert: %w", err)
	}
	return d, nil
}

// Get returns one document.
func (s *Store) Get(ctx context.Context, id string) (Doc, error) {
	row := s.db.QueryRowContext(ctx, selectCols+` WHERE id=?`, strings.TrimSpace(id))
	d, err := scan(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Doc{}, ErrNotFound
	}
	return d, err
}

// List returns documents newest first.
func (s *Store) List(ctx context.Context, f Filter) ([]Doc, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 200 {
		limit = 200
	}
	query := selectCols + ` WHERE 1=1`
	args := make([]any, 0, 4)
	if v := strings.TrimSpace(f.NodeID); v != "" {
		query += ` AND node_id=?`
		args = append(args, v)
	}
	if v := strings.TrimSpace(f.SiteID); v != "" {
		query += ` AND site_id=?`
		args = append(args, v)
	}
	if f.Status != "" {
		if err := validateStatus(f.Status); err != nil {
			return nil, err
		}
		query += ` AND status=?`
		args = append(args, string(f.Status))
	}
	query += ` ORDER BY updated_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Doc, 0, limit)
	for rows.Next() {
		d, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Update applies a partial patch, appends an optional step and refreshes the
// timestamp in one write.
func (s *Store) Update(ctx context.Context, id string, p Patch) (Doc, error) {
	if s.w == nil {
		return Doc{}, errors.New("ai docs: write store unavailable")
	}
	d, err := s.Get(ctx, id)
	if err != nil {
		return Doc{}, err
	}
	if err := applyPatch(&d, p, s.now().UTC().UnixMilli()); err != nil {
		return Doc{}, err
	}
	d.UpdatedAt = s.now().UTC().UnixMilli()
	raw, err := json.Marshal(d.Steps)
	if err != nil {
		return Doc{}, err
	}
	if err := s.w.Exec(ctx, `UPDATE sp_ai_docs SET node_id=?,site_id=?,title=?,goal=?,
		steps_json=?,status=?,blockers=?,conv_id=?,updated_at=? WHERE id=?`,
		d.NodeID, d.SiteID, d.Title, d.Goal, string(raw), string(d.Status),
		d.Blockers, d.ConvID, d.UpdatedAt, d.ID); err != nil {
		return Doc{}, fmt.Errorf("ai docs: update: %w", err)
	}
	return d, nil
}

// Delete removes one document. A missing id is not an error so a retried
// cleanup is idempotent.
func (s *Store) Delete(ctx context.Context, id string) error {
	if s.w == nil {
		return errors.New("ai docs: write store unavailable")
	}
	return s.w.Exec(ctx, `DELETE FROM sp_ai_docs WHERE id=?`, strings.TrimSpace(id))
}

const selectCols = `SELECT id,node_id,site_id,title,goal,steps_json,status,blockers,
	conv_id,created_at,updated_at FROM sp_ai_docs`

type scanner interface{ Scan(...any) error }

func scan(row scanner) (Doc, error) {
	var d Doc
	var raw, status string
	if err := row.Scan(&d.ID, &d.NodeID, &d.SiteID, &d.Title, &d.Goal, &raw,
		&status, &d.Blockers, &d.ConvID, &d.CreatedAt, &d.UpdatedAt); err != nil {
		return Doc{}, err
	}
	d.Status = Status(status)
	if err := json.Unmarshal([]byte(raw), &d.Steps); err != nil {
		return Doc{}, fmt.Errorf("ai docs: decode steps: %w", err)
	}
	if d.Steps == nil {
		d.Steps = []Step{}
	}
	return d, nil
}

func applyPatch(d *Doc, p Patch, now int64) error {
	if p.NodeID != nil {
		d.NodeID = strings.TrimSpace(*p.NodeID)
	}
	if p.SiteID != nil {
		d.SiteID = strings.TrimSpace(*p.SiteID)
	}
	if p.Title != nil {
		d.Title = strings.TrimSpace(*p.Title)
	}
	if p.Goal != nil {
		d.Goal = strings.TrimSpace(*p.Goal)
	}
	if p.Blockers != nil {
		d.Blockers = strings.TrimSpace(*p.Blockers)
	}
	if p.ConvID != nil {
		d.ConvID = strings.TrimSpace(*p.ConvID)
	}
	if p.Status != nil {
		d.Status = *p.Status
	}
	if p.Step != nil {
		if err := validateStep(*p.Step); err != nil {
			return err
		}
		if len(d.Steps) >= 80 {
			return errors.New("ai docs: too many steps (max 80)")
		}
		d.Steps = append(d.Steps, normalizeStep(*p.Step, now))
	}
	return validateDoc(*d)
}

func normalizeStep(step Step, now int64) Step {
	step.Title = strings.TrimSpace(step.Title)
	step.Result = strings.TrimSpace(step.Result)
	if step.At == 0 {
		step.At = now
	}
	return step
}

func validateCreate(in CreateInput) error {
	if strings.TrimSpace(in.Title) == "" {
		return errors.New("ai docs: title is required")
	}
	return validateDoc(Doc{Title: in.Title, Goal: in.Goal, Status: statusOr(in.Status),
		Blockers: in.Blockers})
}

func validateDoc(d Doc) error {
	if n := utf8.RuneCountInString(d.Title); n == 0 || n > 200 {
		return errors.New("ai docs: title must be 1-200 characters")
	}
	if utf8.RuneCountInString(d.Goal) > 4000 {
		return errors.New("ai docs: goal is too long (max 4000)")
	}
	if utf8.RuneCountInString(d.Blockers) > 2000 {
		return errors.New("ai docs: blockers are too long (max 2000)")
	}
	return validateStatus(d.Status)
}

func validateStep(step Step) error {
	if n := utf8.RuneCountInString(strings.TrimSpace(step.Title)); n == 0 || n > 200 {
		return errors.New("ai docs: step title must be 1-200 characters")
	}
	if utf8.RuneCountInString(step.Result) > 4000 {
		return errors.New("ai docs: step result is too long (max 4000)")
	}
	if step.DurationMS < 0 {
		return errors.New("ai docs: step duration cannot be negative")
	}
	return nil
}

func validateStatus(s Status) error {
	switch s {
	case Active, Blocked, Done:
		return nil
	default:
		return fmt.Errorf("ai docs: status must be active, blocked or done (got %q)", s)
	}
}

func statusOr(s Status) Status {
	if s == "" {
		return Active
	}
	return s
}

func newID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "doc_" + hex.EncodeToString(b[:]), nil
}
