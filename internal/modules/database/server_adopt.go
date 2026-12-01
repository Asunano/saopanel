package database

// Adopting a server the panel did not install. The credential is verified
// before anything is written, then persisted through the same 0600 server
// secret mechanism used by every other non-socket server.

import (
	"context"
	"net"
	"strconv"
	"strings"
	"time"

	mysql "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
)

const adoptVerifyTimeout = 10 * time.Second

// AdoptServer registers an existing MySQL/PostgreSQL server as adopted or
// read-only. Existing adopted/read-only rows may rotate their DSN only in the
// same mode; a mode change or a managed row is a conflict.
func (m *Module) AdoptServer(ctx context.Context, in AdoptServerInput) (Server, error) {
	if err := requireAdmin(ctx); err != nil {
		return Server{}, err
	}
	id, engine, mode, err := adoptionInput(in)
	if err != nil {
		return Server{}, err
	}

	mu := m.lock(id)
	mu.Lock()
	defer mu.Unlock()
	existing, exists, err := m.adoptionTarget(ctx, id, engine, mode)
	if err != nil {
		return Server{}, err
	}
	spec, err := parseAdminDSN(engine, in.DSN)
	if err != nil {
		return Server{}, err
	}
	verify := m.verifyAdminDSN
	if verify == nil {
		verify = verifyAdminSpec
	}
	if err := verify(ctx, spec); err != nil {
		return Server{}, err
	}
	target := m.adoptedServerRow(existing, exists, id, engine, mode, spec.secretDSN)
	tmp, final, err := m.stageServerAdminSecret(id, spec.secretDSN)
	if err != nil {
		return Server{}, err
	}
	if err := m.servers.UpsertServer(ctx, target); err != nil {
		m.discardSecret(tmp)
		return Server{}, err
	}
	if err := renameSecret(tmp, final); err != nil {
		m.rollbackAdoption(ctx, id, existing, exists)
		m.discardSecret(tmp)
		return Server{}, err
	}
	target.HasAdminSecret = true
	updated, err := m.servers.GetServer(ctx, id)
	if err != nil {
		if m.deps.Logger != nil {
			m.deps.Logger.Warn("database.server_adopt_reload", "id", id, "err", err)
		}
		updated = target
	}
	m.audit(ctx, "database.server_adopt", id, engine, map[string]any{
		"management_mode": mode, "listen": target.Listen, "updated": exists,
		"auth_mode": authModeSecret,
	})
	return updated, nil
}

func adoptionInput(in AdoptServerInput) (string, string, string, error) {
	id := strings.TrimSpace(in.ID)
	engine := strings.ToLower(strings.TrimSpace(in.Engine))
	mode := strings.ToLower(strings.TrimSpace(in.ManagementMode))
	if !sourceID.MatchString(id) {
		return "", "", "", coded(CodePathInvalid,
			"id must match ^[a-z0-9][a-z0-9_-]{0,63}$")
	}
	if engine != engineMySQL && engine != enginePostgres {
		return "", "", "", coded(CodeEngine, "adoption supports mysql and postgres only")
	}
	if mode != managementAdopted && mode != managementReadonly {
		return "", "", "", coded(CodeServerAdoptInvalid,
			"management_mode must be adopted or readonly")
	}
	if strings.TrimSpace(in.Confirm) != id {
		return "", "", "", coded(CodeConfirmInvalid, "confirm must equal the server id")
	}
	return id, engine, mode, nil
}

func (m *Module) adoptionTarget(ctx context.Context, id, engine, mode string) (Server, bool, error) {
	existing, err := m.servers.GetServer(ctx, id)
	if codeOf(err) == CodeServerNotFound {
		return Server{}, false, nil
	}
	if err != nil {
		return Server{}, false, err
	}
	if err := checkAdoptionTarget(existing, engine, mode); err != nil {
		return Server{}, false, err
	}
	return existing, true, nil
}

func checkAdoptionTarget(existing Server, engine, mode string) error {
	if existing.Engine != engine {
		return coded(CodeServerConflict, "server "+existing.ID+" already exists with engine "+
			existing.Engine+", not "+engine)
	}
	switch existing.ManagementMode {
	case managementManaged:
		return coded(CodeServerConflict,
			"server "+existing.ID+" is managed by the panel and cannot be adopted")
	case managementAdopted, managementReadonly:
		if existing.ManagementMode != mode {
			return coded(CodeServerConflict, "server "+existing.ID+" already exists as "+
				existing.ManagementMode+"; refusing to change it to "+mode+
				" (re-adopt with the same mode)")
		}
		return nil
	default:
		return coded(CodeServerConflict, "server "+existing.ID+
			" has an unsupported management mode and cannot be adopted")
	}
}

func (m *Module) adoptedServerRow(existing Server, exists bool, id, engine, mode, dsn string) Server {
	now := m.deps.Now().UTC()
	listen := adminListenAddress(engine, dsn)
	if exists {
		existing.Engine = engine
		existing.Listen = listen
		existing.ManagementMode = mode
		existing.AuthMode = authModeSecret
		existing.AdminSecretRef = serverSecretRef(id)
		existing.State = serverStateRunning
		existing.LastOKAt = now
		existing.HasAdminSecret = true
		return existing
	}
	return Server{
		ID: id, NodeID: localNodeID, Engine: engine, Listen: listen,
		ManagementMode: mode, AuthMode: authModeSecret,
		AdminSecretRef: serverSecretRef(id), Capabilities: adoptionCapabilities(engine),
		State: serverStateRunning, CreatedAt: now, LastOKAt: now, HasAdminSecret: true,
	}
}

func adoptionCapabilities(engine string) []string {
	if want, ok := localEngineFor(engine); ok {
		return append([]string{}, want.Capabilities...)
	}
	return []string{}
}

func adminListenAddress(engine, dsn string) string {
	switch engine {
	case engineMySQL:
		cfg, err := mysql.ParseDSN(normalizeMySQLDSN(dsn))
		if err == nil {
			return cfg.Addr
		}
	case enginePostgres:
		cfg, err := pgx.ParseConfig(dsn)
		if err == nil && cfg.Host != "" {
			if strings.HasPrefix(cfg.Host, "/") {
				return cfg.Host
			}
			return net.JoinHostPort(cfg.Host, strconv.Itoa(int(cfg.Port)))
		}
	}
	return ""
}

func verifyAdminSpec(ctx context.Context, spec remoteSpec) error {
	runCtx, cancel := context.WithTimeout(ctx, adoptVerifyTimeout)
	defer cancel()
	s, err := openAdminSpec(runCtx, spec)
	if err != nil {
		return err
	}
	defer s.Close()
	var n int
	if err := s.conn.QueryRowContext(runCtx, "SELECT 1").Scan(&n); err != nil {
		return remoteError(spec.engine, err)
	}
	if n != 1 {
		return coded(CodeInternal, "database connection check failed")
	}
	return nil
}

func (m *Module) rollbackAdoption(ctx context.Context, id string, existing Server, exists bool) {
	var err error
	if exists {
		err = m.servers.UpsertServer(ctx, existing)
	} else {
		err = m.servers.DeleteServer(ctx, id)
	}
	if err != nil && m.deps.Logger != nil {
		m.deps.Logger.Warn("database.server_adopt_rollback", "id", id, "err", err)
	}
}
