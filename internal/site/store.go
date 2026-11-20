package site

// The site table: reads, writes and the domain-uniqueness rule. Rendering and
// nginx live elsewhere; this file only knows the row.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"saopanel/internal/store/writer"
)

// ErrNotFound is returned for an unknown site id.
var ErrNotFound = errors.New("site not found")

// Store reads and writes sp_sites.
type Store struct {
	db  *sql.DB
	w   *writer.Writer
	now func() time.Time
}

// NewStore builds a store.
func NewStore(db *sql.DB, w *writer.Writer, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, w: w, now: now}
}

const siteColumns = `id, name, domains, root, runtime, listen_port, created_at, updated_at`

// Save inserts or updates a site. The caller has already validated it.
func (s *Store) Save(ctx context.Context, v Site) (Site, error) {
	now := s.now().UTC()
	if v.CreatedAt.IsZero() {
		v.CreatedAt = now
	}
	v.UpdatedAt = now
	err := s.w.Exec(ctx, `INSERT INTO sp_sites
			(id, name, domains, root, runtime, listen_port, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			name=excluded.name, domains=excluded.domains, root=excluded.root,
			runtime=excluded.runtime, listen_port=excluded.listen_port,
			updated_at=excluded.updated_at`,
		v.ID, v.Name, EncodeDomains(v.Domains), v.Root, string(v.Runtime), v.Listen,
		v.CreatedAt.UnixMilli(), v.UpdatedAt.UnixMilli())
	if err != nil {
		return Site{}, fmt.Errorf("save site: %w", err)
	}
	// Read back instead of returning the struct we sent: an upsert keeps the
	// original created_at, so the local copy would report a timestamp the next
	// GET contradicts. The write is already committed here.
	return s.Get(ctx, v.ID)
}

// Get returns one site.
func (s *Store) Get(ctx context.Context, id string) (Site, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+siteColumns+` FROM sp_sites WHERE id = ?`, id)
	v, err := scanSite(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Site{}, ErrNotFound
	}
	return v, err
}

// List returns every site, oldest first.
func (s *Store) List(ctx context.Context) ([]Site, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+siteColumns+` FROM sp_sites ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Site, 0, 8)
	for rows.Next() {
		v, err := scanSite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// Delete removes one row. It never touches the web root: the row is the index,
// the directory is the operator's data.
func (s *Store) Delete(ctx context.Context, id string) error {
	return s.w.Exec(ctx, `DELETE FROM sp_sites WHERE id = ?`, id)
}

// DomainOwner returns the site that already claims a domain, or "".
func (s *Store) DomainOwner(ctx context.Context, domain, exceptID string) (string, error) {
	list, err := s.List(ctx)
	if err != nil {
		return "", err
	}
	for _, v := range list {
		if v.ID == exceptID {
			continue
		}
		for _, d := range v.Domains {
			if d == domain {
				return v.ID, nil
			}
		}
	}
	return "", nil
}

func scanSite(row interface{ Scan(...any) error }) (Site, error) {
	var v Site
	var domains, runtime string
	var created, updated int64
	if err := row.Scan(&v.ID, &v.Name, &domains, &v.Root, &runtime, &v.Listen, &created, &updated); err != nil {
		return Site{}, err
	}
	d, err := DecodeDomains(domains)
	if err != nil {
		return Site{}, fmt.Errorf("site %s: domains: %w", v.ID, err)
	}
	v.Domains = d
	v.Runtime = Runtime(runtime)
	v.CreatedAt = time.UnixMilli(created).UTC()
	v.UpdatedAt = time.UnixMilli(updated).UTC()
	return v, nil
}
