// Package composerepo is the agent-side repository for the Compose projects the
// panel stores: sp_docker_compose_projects (migrations/node/0044).
//
// It is a storage layer and nothing else. The compose manager owns path
// validation, file writes and the Docker CLI; this package only answers "which
// directory belongs to this project, and where did that choice come from".
// Keeping the mapping in the node database (state/node.db) is what makes a
// custom project directory survive an agent restart: the default root can be
// derived from the project name, a user's choice cannot.
//
// The table has no node_id. A node database belongs to exactly one agent
// (agent-data-ownership §2.8), so there is no second owner to disambiguate.
package composerepo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrNotFound is an unknown project. The compose manager turns it into its own
// 404 when a caller asks for the mapping of a project the panel never stored.
var ErrNotFound = errors.New("composerepo: not found")

// Storage sources. The manager writes one of these; a discovered project (from
// container labels, with no row here) is marked by the manager itself.
const (
	SourceDefault = "default"
	SourceCustom  = "custom"
)

// Record is one project -> directory mapping.
type Record struct {
	Project   string
	Dir       string
	Source    string
	CreatedAt time.Time
}

// Repo reads and writes the node's Compose-project table through one database
// handle. The zero value is not usable; New is the only constructor.
type Repo struct {
	db  *sql.DB
	now func() time.Time
}

// New builds a repository. now is injected so tests get deterministic
// timestamps; nil means time.Now.
func New(db *sql.DB, now func() time.Time) *Repo {
	if now == nil {
		now = time.Now
	}
	return &Repo{db: db, now: now}
}

// Get returns one mapping. ErrNotFound is returned for an absent project, not a
// raw driver error.
func (r *Repo) Get(ctx context.Context, project string) (Record, error) {
	project = strings.TrimSpace(project)
	if project == "" {
		return Record{}, ErrNotFound
	}
	var rec Record
	var created int64
	err := r.db.QueryRowContext(ctx,
		`SELECT project, project_dir, source, created_at
		   FROM sp_docker_compose_projects WHERE project = ?`, project).
		Scan(&rec.Project, &rec.Dir, &rec.Source, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return Record{}, ErrNotFound
	}
	if err != nil {
		return Record{}, fmt.Errorf("composerepo: get %s: %w", project, err)
	}
	rec.CreatedAt = time.Unix(created, 0).UTC()
	return rec, nil
}

// Upsert writes or replaces the mapping for rec.Project. created_at is kept
// from the first insert: it says when the panel started owning the directory,
// not when the YAML was last saved.
func (r *Repo) Upsert(ctx context.Context, rec Record) error {
	project := strings.TrimSpace(rec.Project)
	dir := strings.TrimSpace(rec.Dir)
	source := strings.TrimSpace(rec.Source)
	if project == "" || dir == "" {
		return errors.New("composerepo: project and dir are required")
	}
	if source != SourceDefault && source != SourceCustom {
		return fmt.Errorf("composerepo: invalid source %q", source)
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO sp_docker_compose_projects (project, project_dir, source, created_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(project) DO UPDATE SET
		    project_dir = excluded.project_dir,
		    source      = excluded.source`,
		project, dir, source, r.now().UTC().Unix())
	if err != nil {
		return fmt.Errorf("composerepo: upsert %s: %w", project, err)
	}
	return nil
}

// Delete removes one mapping. An absent row is not an error: removal is also
// called after a directory has already been cleaned up.
func (r *Repo) Delete(ctx context.Context, project string) error {
	project = strings.TrimSpace(project)
	if project == "" {
		return nil
	}
	if _, err := r.db.ExecContext(ctx,
		`DELETE FROM sp_docker_compose_projects WHERE project = ?`, project); err != nil {
		return fmt.Errorf("composerepo: delete %s: %w", project, err)
	}
	return nil
}

// List returns every mapping, ordered by project so a list response is stable.
func (r *Repo) List(ctx context.Context) ([]Record, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT project, project_dir, source, created_at
		   FROM sp_docker_compose_projects ORDER BY project`)
	if err != nil {
		return nil, fmt.Errorf("composerepo: list: %w", err)
	}
	defer rows.Close()
	out := make([]Record, 0, 8)
	for rows.Next() {
		var rec Record
		var created int64
		if err := rows.Scan(&rec.Project, &rec.Dir, &rec.Source, &created); err != nil {
			return nil, fmt.Errorf("composerepo: list scan: %w", err)
		}
		rec.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("composerepo: list: %w", err)
	}
	return out, nil
}
