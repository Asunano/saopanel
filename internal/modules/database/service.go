package database

import (
	"context"
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/store/writer"
)

var sourceID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Deps is the composition-root wiring. A zero value is legal for
// `saopanel module list`: every operation refuses with database_store_unavailable.
type Deps struct {
	DB        *sql.DB
	Writer    *writer.Writer
	DataDir   string
	AppsRoot  string
	AllowDirs []string
	Logger    *slog.Logger
	Now       func() time.Time
}

// Module implements registry.Module.
type Module struct {
	deps  Deps
	st    *sourceStore
	locks sync.Map // id -> *sync.Mutex
}

func New(d Deps) *Module {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Module{deps: d, st: newSourceStore(d.DB, d.Writer, d.Now)}
}

// Start prepares the secret directory. SQLite needs no secret, but creating
// the directory here means a future MySQL/Postgres registration cannot fall
// back to a world-readable location.
func (m *Module) Start(context.Context) error {
	if strings.TrimSpace(m.deps.DataDir) == "" {
		return nil
	}
	dir := filepath.Join(m.deps.DataDir, "secrets", "databases")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		m.deps.Logger.Warn("database.secret_dir", "path", dir, "err", err)
		return nil
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		m.deps.Logger.Warn("database.secret_dir.chmod", "path", dir, "err", err)
	}
	return nil
}

func (m *Module) source(ctx context.Context, id string) (Source, error) {
	src, err := m.st.Get(ctx, id)
	if err != nil {
		return Source{}, err
	}
	if src.Engine != "sqlite" {
		return Source{}, coded(CodeEngine, "only SQLite is implemented in M4-A")
	}
	return src, nil
}

func (m *Module) openSource(ctx context.Context, src Source) (*sql.DB, error) {
	if src.Engine != "sqlite" {
		return nil, coded(CodeEngine, "only SQLite is implemented in M4-A")
	}
	path, err := m.canonicalSQLitePath(src.SQLitePath)
	if err != nil {
		return nil, err
	}
	if path != src.SQLitePath {
		return nil, coded(CodePathChanged, "sqlite_path changed since registration")
	}
	return openSQLite(ctx, path)
}

// Register validates a SQLite file and stores its canonical path. It probes
// the file before writing the registry row, so a row never claims a database
// that cannot be read.
func (m *Module) RegisterSource(ctx context.Context, in RegisterInput) (Source, error) {
	id := strings.TrimSpace(in.ID)
	if !sourceID.MatchString(id) {
		err := coded(CodePathInvalid, "id must match ^[a-z0-9][a-z0-9_-]{0,63}$")
		m.audit(ctx, "database.register", id, "sqlite", map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	engine := strings.TrimSpace(in.Engine)
	if engine == "" {
		engine = "sqlite"
	}
	if engine != "sqlite" {
		err := coded(CodeEngine, "only SQLite is implemented in M4-A")
		m.audit(ctx, "database.register", id, engine, map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	path, err := m.canonicalSQLitePath(in.SQLitePath)
	if err != nil {
		m.audit(ctx, "database.register", id, engine, map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	db, err := openSQLite(ctx, path)
	if err != nil {
		m.audit(ctx, "database.register", id, engine, map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	var n int
	err = db.QueryRowContext(ctx, `SELECT COUNT(1) FROM sqlite_master`).Scan(&n)
	db.Close()
	if err != nil {
		err = sqliteError(err)
		m.audit(ctx, "database.register", id, engine, map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	name := strings.TrimSpace(in.DisplayName)
	if name == "" {
		name = id
	}
	src, err := m.st.Insert(ctx, Source{
		ID: id, Engine: engine, DisplayName: name, SQLitePath: path,
		QueryEnabled: false, ReadOnly: true, LastOKAt: m.deps.Now().UTC(),
	})
	if err != nil {
		m.audit(ctx, "database.register", id, engine, map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	m.audit(ctx, "database.register", id, engine, map[string]any{"query_enabled": false})
	return src, nil
}

func (m *Module) List(ctx context.Context) (ListResult, error) {
	sources, err := m.st.List(ctx)
	if err != nil {
		return ListResult{}, err
	}
	roots, rootErr := m.allowRoots()
	return ListResult{
		Sources: sources, Count: len(sources),
		SQLiteEnabled: rootErr == nil && len(roots) > 0,
		AllowDirs:     roots,
	}, nil
}

func (m *Module) Unregister(ctx context.Context, id string) error {
	err := m.st.Delete(ctx, id)
	extra := map[string]any{}
	if err != nil {
		extra["error"] = codeOf(err)
	}
	m.audit(ctx, "database.unregister", id, "sqlite", extra)
	return err
}

func (m *Module) SetQueryEnabled(ctx context.Context, id string, enabled bool) (Source, error) {
	src, err := m.st.SetQueryEnabled(ctx, strings.TrimSpace(id), enabled)
	extra := map[string]any{"enabled": enabled}
	if err != nil {
		extra["error"] = codeOf(err)
	}
	m.audit(ctx, "database.query_enabled", id, "sqlite", extra)
	return src, err
}

func (m *Module) lock(id string) *sync.Mutex {
	v, _ := m.locks.LoadOrStore(id, &sync.Mutex{})
	return v.(*sync.Mutex)
}

func (m *Module) markProbe(ctx context.Context, id string, ok bool, code string) {
	runCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := m.st.SetProbe(runCtx, id, ok, code); err != nil {
		m.deps.Logger.Warn("database.probe_state", "id", id, "err", err)
	}
	_ = ctx
}

func (m *Module) audit(ctx context.Context, event, id, engine string, extra map[string]any) {
	if extra == nil {
		extra = map[string]any{}
	}
	extra["id"] = id
	extra["engine"] = engine
	audit.Emit(ctx, audit.Event{
		Event: event, Module: Name, Tool: event,
		Actor: actor(ctx), Extra: extra,
	})
}

func actor(ctx context.Context) string {
	if a := approval.ActorFrom(ctx); a != "" {
		return a
	}
	return "panel"
}
