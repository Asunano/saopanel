package history

// Writing transcripts, including the browser's optimistic save.
//
// Save is the internal writers' unconditional upsert (the server draft, tools,
// tests). SaveIfUnchanged is the browser's conditional save: it lands only on
// the updated_at the editor read, so a second tab's stale copy is a conflict
// instead of a silent overwrite.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// Save upserts a transcript. CreatedAt is preserved on update; UpdatedAt is
// refreshed by the store.
func (s *Store) Save(ctx context.Context, c Conversation) error {
	_, err := s.upsert(ctx, c, nil)
	return err
}

// SaveIfUnchanged is Save with an optimistic precondition: base is the
// updated_at the caller last read, and a stale base returns ErrConflict
// without touching the row. This is what keeps two tabs editing one
// conversation from silently overwriting each other.
func (s *Store) SaveIfUnchanged(ctx context.Context, c Conversation, base int64) error {
	_, err := s.upsert(ctx, c, &base)
	return err
}

// UpdatedAt reads one conversation's version without decoding the transcript.
// It is the "current updated_at" a conflict response carries.
func (s *Store) UpdatedAt(ctx context.Context, id string) (int64, error) {
	var at int64
	err := s.db.QueryRowContext(ctx,
		`SELECT updated_at FROM ai_conversations WHERE id = ?`, id).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return at, err
}

// resultExecer is the row-count capable writer. The production writer always
// supports it; a test that injects a bare Execer falls back to a read-check.
type resultExecer interface {
	ExecResult(ctx context.Context, query string, args ...any) (int64, error)
}

// upsert writes the row and reports how many rows changed. base == nil means
// unconditional; otherwise the write only lands on the version the caller read.
func (s *Store) upsert(ctx context.Context, c Conversation, base *int64) (int64, error) {
	v, err := s.saveValues(c)
	if err != nil {
		return 0, err
	}
	if base == nil {
		return s.execUnconditional(ctx, v)
	}
	return s.execIfUnchanged(ctx, v, *base)
}

// execUnconditional is the plain upsert every internal writer uses (drafts,
// tests, tools): whoever writes last wins, which is correct for one owner.
func (s *Store) execUnconditional(ctx context.Context, v saveValues) (int64, error) {
	res, ok := s.w.(resultExecer)
	if !ok {
		return 1, s.w.Exec(ctx, upsertSQL, v.upsertArgs()...)
	}
	return res.ExecResult(ctx, upsertSQL, v.upsertArgs()...)
}

// execIfUnchanged is the browser's conditional save. An UPDATE ... WHERE
// updated_at = base either lands (the version is still current) or matches
// nothing; the INSERT then only runs for "this conversation must be new". A
// row deleted since the read is a conflict, not a resurrection, and a row
// created concurrently makes the DO NOTHING insert return 0. Either way the
// update is never lost, which is why the check is not a read-then-write.
func (s *Store) execIfUnchanged(ctx context.Context, v saveValues, base int64) (int64, error) {
	res, ok := s.w.(resultExecer)
	if !ok {
		return s.conditionalByRead(ctx, v, base)
	}
	if base > 0 {
		rows, err := res.ExecResult(ctx, updateSQL, v.updateArgs(base)...)
		if err != nil {
			return 0, err
		}
		if rows == 0 {
			return 0, ErrConflict
		}
		return rows, nil
	}
	rows, err := res.ExecResult(ctx, insertOnlySQL, v.insertArgs()...)
	if err != nil {
		return 0, err
	}
	if rows == 0 {
		return 0, ErrConflict
	}
	return rows, nil
}

// conditionalByRead is the fallback for a test Execer without row counts. It
// is not atomic, but the production writer always takes the path above.
func (s *Store) conditionalByRead(ctx context.Context, v saveValues, base int64) (int64, error) {
	cur, err := s.UpdatedAt(ctx, v.id)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return 0, err
	}
	missing := errors.Is(err, ErrNotFound)
	if (!missing && cur != base) || (missing && base > 0) {
		return 0, ErrConflict
	}
	return 1, s.w.Exec(ctx, upsertSQL, v.upsertArgs()...)
}

// saveValues is one row's columns, rendered once so the three statements below
// cannot drift in parameter order.
type saveValues struct {
	id, title, preview, model, provider, status, accessMode, items string
	createdAt, updatedAt                                           int64
}

// saveValues validates the row and fills the defaults. An empty model or
// provider keeps the stored column: the browser's save sends whatever its own
// form holds, and a chat whose provider was not picked sends two empty strings,
// so without this the conversation would lose the name the sidebar shows
// (F-04). The rule lives in the store, so every writer is covered, not only the
// HTTP handler.
func (s *Store) saveValues(c Conversation) (saveValues, error) {
	if strings.TrimSpace(c.ID) == "" {
		return saveValues{}, errors.New("ai history: id is required")
	}
	items, err := json.Marshal(c.Items)
	if err != nil {
		return saveValues{}, err
	}
	now := s.now().UnixMilli()
	if c.CreatedAt == 0 {
		c.CreatedAt = now
	}
	status := strings.TrimSpace(c.Status)
	if status == "" {
		status = "done"
	}
	return saveValues{
		id: c.ID, title: c.Title, preview: c.Preview, model: c.Model,
		provider: c.Provider, status: status, accessMode: strings.TrimSpace(c.AccessMode),
		items: string(items), createdAt: c.CreatedAt, updatedAt: now,
	}, nil
}

func (v saveValues) upsertArgs() []any {
	return []any{v.id, v.title, v.preview, v.model, v.provider, v.status,
		v.accessMode, v.items, v.createdAt, v.updatedAt, v.accessMode}
}

func (v saveValues) insertArgs() []any {
	return []any{v.id, v.title, v.preview, v.model, v.provider, v.status,
		v.accessMode, v.items, v.createdAt, v.updatedAt}
}

// updateArgs writes every column the upsert writes, including the CASE guards
// that keep a blank model/provider/access_mode from erasing the stored value.
func (v saveValues) updateArgs(base int64) []any {
	return []any{v.title, v.preview, v.model, v.model, v.provider, v.provider,
		v.status, v.accessMode, v.accessMode, v.items, v.updatedAt, v.id, base}
}

const upsertSQL = `INSERT INTO ai_conversations
		(id, title, preview, model, provider, status, access_mode, items_json, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, COALESCE(NULLIF(?, ''), 'workspace'), ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			title = excluded.title,
			preview = excluded.preview,
			model = CASE WHEN excluded.model <> '' THEN excluded.model ELSE model END,
			provider = CASE WHEN excluded.provider <> '' THEN excluded.provider ELSE provider END,
			status = excluded.status,
			access_mode = CASE WHEN ? <> '' THEN excluded.access_mode ELSE access_mode END,
			items_json = excluded.items_json,
			updated_at = excluded.updated_at`

// insertOnlySQL is the "this conversation must not exist yet" half of a
// conditional save (base 0). A conflict leaves the row untouched.
const insertOnlySQL = `INSERT INTO ai_conversations
		(id, title, preview, model, provider, status, access_mode, items_json, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, COALESCE(NULLIF(?, ''), 'workspace'), ?, ?, ?)
		ON CONFLICT(id) DO NOTHING`

// updateSQL is the conditional update: it matches only the version the caller
// read, so a concurrent writer makes it affect zero rows.
const updateSQL = `UPDATE ai_conversations SET
		title = ?,
		preview = ?,
		model = CASE WHEN ? <> '' THEN ? ELSE model END,
		provider = CASE WHEN ? <> '' THEN ? ELSE provider END,
		status = ?,
		access_mode = CASE WHEN ? <> '' THEN ? ELSE access_mode END,
		items_json = ?,
		updated_at = ?
		WHERE id = ? AND updated_at = ?`
