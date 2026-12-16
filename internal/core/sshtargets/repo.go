package sshtargets

// SQL only: this file moves rows between the panel database and Target. It
// knows nothing about encryption, SSH or HTTP; the service layer seals the
// credential before it gets here and the API layer never sees a Target.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const targetColumns = `id, name, host, port, user_name, auth_type, secret_cipher,
	known_hosts, proxy_jump, created_by, created_at, updated_at, last_used_at`

type repo struct {
	db  *sql.DB
	now func() time.Time
}

func newRepo(db *sql.DB, now func() time.Time) *repo {
	if now == nil {
		now = time.Now
	}
	return &repo{db: db, now: now}
}

func (r *repo) create(ctx context.Context, t Target) (Target, error) {
	t.CreatedAt = r.now().UTC()
	t.UpdatedAt = t.CreatedAt
	_, err := r.db.ExecContext(ctx, `INSERT INTO ssh_targets
		(id, name, host, port, user_name, auth_type, secret_cipher, known_hosts,
		 proxy_jump, created_by, created_at, updated_at, last_used_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,NULL)`,
		t.ID, t.Name, t.Host, t.Port, t.User, string(t.AuthType), t.SecretCipher,
		t.KnownHosts, t.ProxyJump, t.CreatedBy,
		t.CreatedAt.Format(time.RFC3339Nano), t.UpdatedAt.Format(time.RFC3339Nano))
	if err != nil {
		if isUnique(err) {
			return Target{}, ErrNameExists
		}
		return Target{}, fmt.Errorf("create ssh target: %w", err)
	}
	return t, nil
}

func (r *repo) get(ctx context.Context, id string) (Target, error) {
	return scanTarget(r.db.QueryRowContext(ctx,
		`SELECT `+targetColumns+` FROM ssh_targets WHERE id = ?`, id))
}

func (r *repo) list(ctx context.Context) ([]Target, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+targetColumns+` FROM ssh_targets ORDER BY name ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list ssh targets: %w", err)
	}
	defer rows.Close()
	out := make([]Target, 0, 8)
	for rows.Next() {
		t, err := scanTarget(rows)
		if err != nil {
			return nil, fmt.Errorf("scan ssh target: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate ssh targets: %w", err)
	}
	return out, nil
}

func (r *repo) update(ctx context.Context, t Target) (Target, error) {
	t.UpdatedAt = r.now().UTC()
	res, err := r.db.ExecContext(ctx, `UPDATE ssh_targets SET
		name = ?, host = ?, port = ?, user_name = ?, auth_type = ?,
		secret_cipher = ?, known_hosts = ?, proxy_jump = ?, updated_at = ?
		WHERE id = ?`,
		t.Name, t.Host, t.Port, t.User, string(t.AuthType), t.SecretCipher,
		t.KnownHosts, t.ProxyJump, t.UpdatedAt.Format(time.RFC3339Nano), t.ID)
	if err != nil {
		if isUnique(err) {
			return Target{}, ErrNameExists
		}
		return Target{}, fmt.Errorf("update ssh target: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Target{}, fmt.Errorf("update ssh target: %w", err)
	}
	if n == 0 {
		return Target{}, ErrNotFound
	}
	return t, nil
}

func (r *repo) delete(ctx context.Context, id string) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM ssh_targets WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete ssh target: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete ssh target: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *repo) countSecrets(ctx context.Context) (int, error) {
	var n int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM ssh_targets WHERE secret_cipher <> ''`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count ssh target secrets: %w", err)
	}
	return n, nil
}

func (r *repo) touch(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE ssh_targets SET last_used_at = ? WHERE id = ?`,
		r.now().UTC().Format(time.RFC3339Nano), id)
	return err
}

// queryer is the read half shared by the pool and (in future) a transaction.
type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func scanTarget(row interface{ Scan(...any) error }) (Target, error) {
	var (
		t                Target
		auth             string
		created, updated string
		lastUsed         sql.NullString
	)
	err := row.Scan(&t.ID, &t.Name, &t.Host, &t.Port, &t.User, &auth,
		&t.SecretCipher, &t.KnownHosts, &t.ProxyJump, &t.CreatedBy,
		&created, &updated, &lastUsed)
	if errors.Is(err, sql.ErrNoRows) {
		return Target{}, ErrNotFound
	}
	if err != nil {
		return Target{}, err
	}
	t.AuthType = AuthType(auth)
	t.CreatedAt = parseTime(created)
	t.UpdatedAt = parseTime(updated)
	if lastUsed.Valid {
		t.LastUsedAt = parseTime(lastUsed.String)
	}
	return t, nil
}

func parseTime(raw string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}
	}
	return t
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
