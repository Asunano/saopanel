package database

import (
	"context"
	"database/sql"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	bkp "saopanel/internal/backup"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/core/rt"
	"saopanel/internal/jobs"
	"saopanel/internal/paths"
	"saopanel/internal/store/writer"
)

var sourceID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

const (
	engineSQLite   = "sqlite"
	engineMySQL    = "mysql"
	enginePostgres = "postgres"
)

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
	Jobs      Queue
	Approvals Approver
	// LocalApps answers "what has the app store installed here", for the
	// one-click management gate and server auto-registration. Nil means the
	// gate can only be opened by hand.
	LocalApps LocalApps
	// Remote is the optional provider-neutral backup copy. Nil is local-only.
	Remote *bkp.Remote
}

// Module implements registry.Module.
type Module struct {
	deps    Deps
	st      *sourceStore
	servers *serverStore
	// verifyAdminDSN checks an adopted credential before it is persisted.
	// Tests replace the real connection with a fake; New never leaves it nil.
	verifyAdminDSN func(context.Context, remoteSpec) error
	// lookPath resolves the dump/import client the job runner will execute.
	// Tests replace it so a Windows runner without mysqldump/pg_dump still
	// exercises the submit path; New never leaves it nil.
	lookPath func(string) (string, error)
	// resolveBackupTools maps a server and operation to the dump/import
	// binaries handed to the job. Tests replace it when they do not want to
	// build a fake app package tree.
	resolveBackupTools serverBackupToolResolver
	// backupFS owns the filesystem primitives used to hand one managed
	// socket backup directory to the packaged service user.
	backupFS serverBackupFS
	// dropDatabase is the destructive primitive behind DeleteServerDatabase.
	// It is injectable so the safe-delete tests can prove DROP is only reached
	// after a ready safety dump without opening a MySQL/PostgreSQL connection.
	dropDatabase func(context.Context, Server, string) error
	locks        sync.Map // id -> *sync.Mutex
	remoteMu     sync.Mutex
}

// Queue is the part of the job service database backups use.
type Queue interface {
	Submit(ctx context.Context, spec jobs.Spec) (jobs.Job, bool, error)
	List(ctx context.Context, limit int) ([]jobs.Job, error)
	Get(ctx context.Context, id string) (jobs.Job, error)
}

// Approver is the approval service the destructive restore/import path uses.
type Approver interface {
	Create(ctx context.Context, req approval.Request) (approval.Approval, error)
	Approve(ctx context.Context, id, by string) (approval.Approval, error)
	Consume(ctx context.Context, nonce, tool, argsHash string) (approval.Approval, error)
}

func New(d Deps) *Module {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	m := &Module{
		deps: d, st: newSourceStore(d.DB, d.Writer, d.Now),
		servers:            newServerStore(d.DB, d.Writer, d.Now),
		lookPath:           exec.LookPath,
		resolveBackupTools: nil,
		backupFS:           defaultServerBackupFS(),
	}
	m.resolveBackupTools = m.defaultServerBackupTools
	m.verifyAdminDSN = verifyAdminSpec
	m.dropDatabase = m.execDropDatabase
	return m
}

// SetJobs attaches the queue after the job service exists.
func (m *Module) SetJobs(q Queue) { m.deps.Jobs = q }

// Start prepares the secret directory. SQLite needs no secret, but MySQL and
// Postgres registrations require this 0700 directory for their 0600 DSN files.
// It also sweeps expired recycle-bin entries: the sweep needs that directory to
// remove their secrets, so it runs after the directory is in place.
func (m *Module) Start(ctx context.Context) error {
	if strings.TrimSpace(m.deps.DataDir) != "" {
		dir := m.secretDir()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			m.deps.Logger.Warn("database.secret_dir", "path", dir, "err", err)
			return nil
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			m.deps.Logger.Warn("database.secret_dir.chmod", "path", dir, "err", err)
		}
		m.sweepJobSecrets(m.deps.Now())
	}
	m.sweepTrashOnStart(ctx)
	if m.deps.Remote != nil && m.deps.Remote.AutoUpload {
		rt.Go("database.backup_remote", func(ctx context.Context) { m.remoteLoop(ctx) })
	}
	return nil
}

func (m *Module) source(ctx context.Context, id string) (Source, error) {
	src, err := m.st.Get(ctx, id)
	if err != nil {
		return Source{}, err
	}
	if !supportedEngine(src.Engine) {
		return Source{}, coded(CodeEngine, "database engine is not supported")
	}
	return src, nil
}

func (m *Module) openSource(ctx context.Context, src Source) (*sql.DB, error) {
	if src.Engine != engineSQLite {
		return nil, coded(CodeEngine, "this database is not SQLite")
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

func supportedEngine(engine string) bool {
	switch engine {
	case engineSQLite, engineMySQL, enginePostgres:
		return true
	default:
		return false
	}
}

// RegisterSource validates and probes the target before writing the registry
// row, so a row never claims a database that cannot be read. Remote engines
// additionally receive a 0600 secret file and a redacted DSN for display.
func (m *Module) RegisterSource(ctx context.Context, in RegisterInput) (Source, error) {
	id := strings.TrimSpace(in.ID)
	engine := strings.ToLower(strings.TrimSpace(in.Engine))
	if engine == "" {
		engine = engineSQLite
	}
	if !sourceID.MatchString(id) {
		err := coded(CodePathInvalid, "id must match ^[a-z0-9][a-z0-9_-]{0,63}$")
		m.audit(ctx, "database.register", id, engine, map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	if !supportedEngine(engine) {
		err := coded(CodeEngine, "database engine is not supported")
		m.audit(ctx, "database.register", id, engine, map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	name := strings.TrimSpace(in.DisplayName)
	if name == "" {
		name = id
	}
	if engine == engineSQLite {
		return m.registerSQLite(ctx, id, name, in.SQLitePath)
	}
	return m.registerRemote(ctx, id, name, engine, in.DSN)
}

func (m *Module) registerSQLite(ctx context.Context, id, name, rawPath string) (Source, error) {
	const engine = engineSQLite
	path, err := m.canonicalSQLitePath(rawPath)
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

func (m *Module) registerRemote(ctx context.Context, id, name, engine, dsn string) (Source, error) {
	spec, err := parseRemoteDSN(engine, dsn)
	if err != nil {
		m.audit(ctx, "database.register", id, engine, map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	if err := m.probeRemote(ctx, spec); err != nil {
		m.audit(ctx, "database.register", id, engine, map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	tmp, final, err := m.stageSecret(id, spec.secretDSN)
	if err != nil {
		m.audit(ctx, "database.register", id, engine, map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	src, err := m.st.Insert(ctx, Source{
		ID: id, Engine: engine, DisplayName: name, DSNRedacted: spec.redacted,
		QueryEnabled: false, ReadOnly: true, HasSecret: true,
		LastOKAt: m.deps.Now().UTC(),
	})
	if err != nil {
		m.discardSecret(tmp)
		m.audit(ctx, "database.register", id, engine, map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = m.st.Delete(ctx, id)
		m.discardSecret(tmp)
		err = coded(CodeSecretCleanup, "cannot store database secret")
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

// Unregister moves a source to the recycle bin. The row and its secret stay
// for TrashRetentionDays; only PurgeTrash removes them for good. The response
// is unchanged: the source is no longer in the live list either way.
func (m *Module) Unregister(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	mu := m.lock(id)
	mu.Lock()
	defer mu.Unlock()

	entry, err := m.st.SoftDelete(ctx, id)
	extra := map[string]any{"trash": true}
	engine := ""
	if err != nil {
		extra["error"] = codeOf(err)
	} else {
		engine = entry.Engine
		extra["purge_at"] = entry.PurgeAt
	}
	m.audit(ctx, "database.unregister", id, engine, extra)
	return err
}

func (m *Module) SetQueryEnabled(ctx context.Context, id string, enabled bool) (Source, error) {
	src, err := m.st.SetQueryEnabled(ctx, strings.TrimSpace(id), enabled)
	extra := map[string]any{"enabled": enabled}
	if err != nil {
		extra["error"] = codeOf(err)
	}
	engine := ""
	if err == nil {
		engine = src.Engine
	}
	m.audit(ctx, "database.query_enabled", id, engine, extra)
	return src, err
}

func (m *Module) secretDir() string {
	if strings.TrimSpace(m.deps.DataDir) == "" {
		return ""
	}
	return paths.Under(m.deps.DataDir).DatabaseSecrets()
}

func (m *Module) secretPath(id string) (string, error) {
	return m.secretPathWithSuffix(id, ".dsn")
}

func (m *Module) adminSecretPath(id string) (string, error) {
	return m.secretPathWithSuffix(id, ".admin.dsn")
}

func (m *Module) secretPathWithSuffix(id, suffix string) (string, error) {
	if !sourceID.MatchString(id) {
		return "", coded(CodePathInvalid, "invalid database id")
	}
	dir := m.secretDir()
	if dir == "" {
		return "", coded(CodeNoStore, "this panel has no secret directory")
	}
	return filepath.Join(dir, id+suffix), nil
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
