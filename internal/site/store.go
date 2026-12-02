package site

// The site table: reads, writes and the domain-uniqueness rule. Rendering and
// nginx live elsewhere; this file only knows the row.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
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
	// locks serialises the writes that touch one site. SQLite would serialise
	// them anyway, one transaction at a time, but "one at a time" is not the
	// same as "the second one knows what the first one did": two changes to
	// the same site that both read version 2 would both try to write
	// version 3, and the second one has to be told it lost rather than
	// overwrite the first. The lock is per site, so two different sites never
	// wait for each other.
	locks sync.Map // site id -> *sync.Mutex
}

// NewStore builds a store.
func NewStore(db *sql.DB, w *writer.Writer, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, w: w, now: now}
}

// lockSite takes the lock for one site and returns the function that releases
// it.
func (s *Store) lockSite(id string) func() {
	v, _ := s.locks.LoadOrStore(id, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

const siteColumns = `id, name, category, domains, root, runtime, listen_port,
	tls, force_https, hsts, php_version, upstream,
	version, template, template_version, created_at, updated_at`

// Save inserts or updates a site. The caller has already validated it.
//
// The version columns are the version history's business, not this method's:
// an update never moves `version`, because the version a site is on is
// decided by the transaction that wrote its configuration. A row that was
// migrated in keeps the version it was migrated in with; only the template
// follows the model, since it is a property of the site itself.
func (s *Store) Save(ctx context.Context, v Site) (Site, error) {
	now := s.now().UTC()
	if strings.TrimSpace(v.Category) == "" {
		v.Category = DefaultCategory
	}
	if v.CreatedAt.IsZero() {
		v.CreatedAt = now
	}
	if v.Version == 0 {
		v.Version = 1
	}
	if v.Template == "" {
		v.Template = string(RuntimeStatic)
	}
	if v.TemplateVersion == 0 {
		v.TemplateVersion = 1
	}
	v.UpdatedAt = now
	err := s.w.Exec(ctx, `INSERT INTO sp_sites
			(id, name, category, domains, root, runtime, listen_port, tls, force_https, hsts,
			 php_version, upstream, version, template, template_version, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			name=excluded.name, category=excluded.category, domains=excluded.domains, root=excluded.root,
			runtime=excluded.runtime, listen_port=excluded.listen_port,
			tls=excluded.tls, force_https=excluded.force_https, hsts=excluded.hsts,
			php_version=excluded.php_version, upstream=excluded.upstream,
			template=excluded.template, template_version=excluded.template_version,
			updated_at=excluded.updated_at`,
		v.ID, v.Name, v.Category, EncodeDomains(v.Domains), v.Root, string(v.Runtime), v.Listen,
		v.TLS, v.ForceHTTPS, v.HSTS, v.PHPVersion, v.Upstream,
		v.Version, v.Template, v.TemplateVersion,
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
	var tls, forceHTTPS, hsts int
	var created, updated int64
	err := row.Scan(&v.ID, &v.Name, &v.Category, &domains, &v.Root, &runtime, &v.Listen,
		&tls, &forceHTTPS, &hsts, &v.PHPVersion, &v.Upstream,
		&v.Version, &v.Template, &v.TemplateVersion, &created, &updated)
	if err != nil {
		return Site{}, err
	}
	d, err := DecodeDomains(domains)
	if err != nil {
		return Site{}, fmt.Errorf("site %s: domains: %w", v.ID, err)
	}
	v.Domains = d
	v.Runtime = Runtime(runtime)
	if strings.TrimSpace(v.Category) == "" {
		v.Category = DefaultCategory
	}
	v.TLS = tls != 0
	v.ForceHTTPS = forceHTTPS != 0
	v.HSTS = hsts != 0
	v.CreatedAt = time.UnixMilli(created).UTC()
	v.UpdatedAt = time.UnixMilli(updated).UTC()
	return v, nil
}
