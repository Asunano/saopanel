package database

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	mysql "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"

	"saopanel/internal/jobs"
	"saopanel/internal/paths"
	"saopanel/pkg/protocol"
)

type serverBackupBins struct {
	DumpBin   string
	ImportBin string
}

// serverBackupToolResolver is injectable so tests can prove the exact job
// payload without building a fake package tree. The production resolver below
// derives packaged binaries from the app id and falls back to PATH for adopted
// servers.
type serverBackupToolResolver func(Server, string) (serverBackupBins, error)

func (m *Module) serverBackupRun(ctx context.Context, srv Server, database, operation, archive, staging string, estimate int64) (*protocol.DatabaseRun, func(), error) {
	noop := func() {}
	bins, err := m.resolveServerBackupBins(srv, operation)
	if err != nil {
		return nil, noop, err
	}
	info, err := m.serverBackupDialInfo(srv)
	if err != nil {
		return nil, noop, err
	}
	secret := ""
	cleanup := noop
	if info.Socket == "" {
		secret, err = m.stageJobPassword(
			fmt.Sprintf("server-%s-%d", srv.ID, time.Now().UnixNano()), info.Password)
		if err != nil {
			return nil, noop, err
		}
		cleanup = func() { discardPanelTemp(secret) }
	}
	run := &protocol.DatabaseRun{
		SourceID: srv.ID, Engine: srv.Engine, Operation: operation,
		Database: database, Host: info.Host, Port: info.Port, User: info.User,
		Socket: info.Socket, DumpBin: bins.DumpBin, ImportBin: bins.ImportBin,
		Archive: archive, Staging: staging, Secret: secret, Prefix: "backup-",
		Keep: serverBackupKeep, Estimate: estimate,
		PublishUser: jobs.RunAsService,
		Actor:       actor(ctx), Tool: "database." + operation,
	}
	return run, cleanup, nil
}

// serverBackupRunAs only drops a socket job to the packaged service account
// when the server is managed by the panel. An adopted/read-only secret DSN can
// name root or another OS account; changing its identity would make a working
// credential fail, so those jobs keep the agent's own identity. TCP jobs keep
// the historical identity too.
func serverBackupRunAs(srv Server, run *protocol.DatabaseRun) string {
	if run == nil || strings.TrimSpace(run.Socket) == "" {
		return ""
	}
	// A socket DSN authenticates by OS user, not by a stored password. The
	// owning user decides which OS identity the dump must run as: root's
	// unix_socket account only accepts root, and the panel's account only
	// accepts saopanel. Getting this wrong makes every backup fail with
	// "Access denied for user 'saopanel'@'localhost'".
	if strings.TrimSpace(run.User) == "root" {
		return jobs.RunAsRoot
	}
	if strings.TrimSpace(run.User) == "saopanel" || run.User == "" {
		return jobs.RunAsService
	}
	if srv.ManagementMode == managementManaged {
		return jobs.RunAsService
	}
	if srv.AuthMode == authModeSocket && strings.TrimSpace(srv.AppID) != "" {
		return jobs.RunAsService
	}
	return ""
}

func (m *Module) resolveServerBackupBins(srv Server, operation string) (serverBackupBins, error) {
	resolver := m.resolveBackupTools
	if resolver == nil {
		resolver = m.defaultServerBackupTools
	}
	return resolver(srv, operation)
}

func (m *Module) defaultServerBackupTools(srv Server, operation string) (serverBackupBins, error) {
	if srv.ManagementMode == managementManaged {
		if appID := serverBackupAppID(srv); appID != "" {
			return m.packagedServerBackupTools(srv, appID, operation)
		}
		return m.pathServerBackupTools(srv.Engine, operation)
	}

	// Adopted/read-only servers keep the administrator's own client when the
	// host has one on PATH. If it does not, an installed store package is the
	// next best source: the panel already owns that tree, so using its client
	// does not widen the trust boundary or change the job's OS identity.
	bins, pathErr := m.pathServerBackupTools(srv.Engine, operation)
	if pathErr == nil {
		return bins, nil
	}
	if codeOf(pathErr) != CodeBackupUnsupported {
		return serverBackupBins{}, pathErr
	}
	appID := packagedServerBackupAppID(srv.Engine)
	if appID == "" {
		return serverBackupBins{}, pathErr
	}
	if bins, err := m.packagedServerBackupTools(srv, appID, operation); err == nil {
		return bins, nil
	}
	return serverBackupBins{}, pathErr
}

// packagedServerBackupAppID is the store app that carries the client tools for
// an engine. Adopted servers do not name an app id, so the engine decides.
func packagedServerBackupAppID(engine string) string {
	switch engine {
	case engineMySQL:
		return "mariadb"
	case enginePostgres:
		return "postgresql"
	default:
		return ""
	}
}

// serverBackupAppID first trusts the row, then recovers the app id from the
// managed socket path. The fallback keeps older managed rows working when the
// app_id column was not populated.
func serverBackupAppID(srv Server) string {
	if appIDRE.MatchString(strings.TrimSpace(srv.AppID)) {
		return strings.TrimSpace(srv.AppID)
	}
	listen := strings.TrimSpace(srv.Listen)
	if listen == "" {
		return ""
	}
	rel, err := filepath.Rel(filepath.Clean(paths.RunDir()), filepath.Clean(listen))
	if err != nil || rel == "." || filepath.IsAbs(rel) || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	first := strings.Split(rel, string(filepath.Separator))[0]
	if appIDRE.MatchString(first) {
		return first
	}
	return ""
}

func (m *Module) packagedServerBackupTools(srv Server, appID, operation string) (serverBackupBins, error) {
	root := strings.TrimSpace(m.deps.AppsRoot)
	if root == "" {
		root = paths.Apps()
	}
	base := filepath.Join(root, appID, "current")
	var dumpCandidates, importCandidates []string
	switch srv.Engine {
	case engineMySQL:
		dumpCandidates = []string{
			filepath.Join(base, "rootfs", "usr", "bin", "mariadb-dump"),
			filepath.Join(base, "rootfs", "usr", "libexec-mariadb", "mariadb-dump"),
			filepath.Join(base, "bin", "mariadb-dump"),
			filepath.Join(base, "sbin", "mariadb-dump"),
			filepath.Join(base, "rootfs", "usr", "bin", "mysqldump"),
		}
		importCandidates = []string{
			filepath.Join(base, "rootfs", "usr", "bin", "mariadb"),
			filepath.Join(base, "rootfs", "usr", "libexec-mariadb", "mariadb"),
			filepath.Join(base, "rootfs", "usr", "bin", "mysql"),
			filepath.Join(base, "bin", "mariadb"),
			filepath.Join(base, "bin", "mysql"),
			filepath.Join(base, "sbin", "mariadb"),
		}
	case enginePostgres:
		dumpCandidates = []string{
			filepath.Join(base, "sbin", "pg_dump"),
			filepath.Join(base, "bin", "pg_dump"),
			filepath.Join(base, "rootfs", "usr", "bin", "pg_dump"),
		}
		importCandidates = []string{
			filepath.Join(base, "sbin", "psql"),
			filepath.Join(base, "bin", "psql"),
			filepath.Join(base, "rootfs", "usr", "bin", "psql"),
		}
	default:
		return serverBackupBins{}, coded(CodeEngine, "database server engine is not supported")
	}
	bins := serverBackupBins{
		DumpBin:   m.firstBackupTool(dumpCandidates),
		ImportBin: m.firstBackupTool(importCandidates),
	}
	if bins.DumpBin == "" {
		missing := "mariadb-dump/mysqldump"
		if srv.Engine == enginePostgres {
			missing = "pg_dump"
		}
		return serverBackupBins{}, missingServerBackupTools(srv.Engine, operation, missing)
	}
	if operation == "restore" && bins.ImportBin == "" {
		missing := "mysql/mariadb"
		if srv.Engine == enginePostgres {
			missing = "psql"
		}
		return serverBackupBins{}, missingServerBackupTools(srv.Engine, operation, missing)
	}
	return bins, nil
}

func (m *Module) pathServerBackupTools(engine, operation string) (serverBackupBins, error) {
	var dumpNames, importNames []string
	switch engine {
	case engineMySQL:
		dumpNames = []string{"mariadb-dump", "mysqldump"}
		importNames = []string{"mariadb", "mysql"}
	case enginePostgres:
		dumpNames = []string{"pg_dump"}
		importNames = []string{"psql"}
	default:
		return serverBackupBins{}, coded(CodeEngine, "database server engine is not supported")
	}
	bins := serverBackupBins{}
	if path := m.firstBackupTool(dumpNames); path != "" {
		bins.DumpBin = path
	} else {
		return serverBackupBins{}, missingServerBackupTools(engine, operation,
			strings.Join(dumpNames, "/"))
	}
	if operation == "restore" {
		if path := m.firstBackupTool(importNames); path != "" {
			bins.ImportBin = path
		} else {
			return serverBackupBins{}, missingServerBackupTools(engine, operation,
				strings.Join(importNames, "/"))
		}
	}
	return bins, nil
}

func (m *Module) firstBackupTool(candidates []string) string {
	for _, candidate := range candidates {
		if strings.TrimSpace(candidate) == "" {
			continue
		}
		if resolved, err := m.lookupBackupTool(candidate); err == nil {
			return resolved
		}
	}
	return ""
}

func (m *Module) lookupBackupTool(name string) (string, error) {
	lookPath := m.lookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	return lookPath(name)
}

func missingServerBackupTools(engine, operation, missing string) error {
	action := "备份"
	if operation == "restore" {
		action = "恢复"
	}
	switch engine {
	case enginePostgres:
		if strings.Contains(missing, "pg_dump") {
			return coded(CodeBackupUnsupported,
				"PostgreSQL "+action+"不可提交：PostgreSQL 包缺少 pg_dump，需要包侧补充 pg_dump/pg_restore，或提供绝对工具路径")
		}
		return coded(CodeBackupUnsupported,
			"PostgreSQL "+action+"不可提交：缺少 "+missing+"；需要安装 PostgreSQL 客户端或提供绝对工具路径")
	case engineMySQL:
		return coded(CodeBackupUnsupported,
			"MySQL/MariaDB "+action+"不可提交：缺少 "+missing+
				"；需要安装客户端或使用包内 mariadb-dump/mariadb")
	default:
		return coded(CodeBackupUnsupported, "database backup tools are unavailable")
	}
}

func (m *Module) serverBackupDialInfo(srv Server) (dialInfo, error) {
	if srv.AuthMode == authModeSocket {
		socket := filepath.Clean(strings.TrimSpace(srv.Listen))
		if !filepath.IsAbs(socket) {
			return dialInfo{}, coded(CodeDSNInvalid, "managed database server has no usable socket address")
		}
		if err := checkAdminSocket(socket); err != nil {
			return dialInfo{}, err
		}
		return dialInfo{Socket: socket, User: "saopanel"}, nil
	}
	dsn, err := m.serverAdminDSN(srv)
	if err != nil {
		return dialInfo{}, err
	}
	switch srv.Engine {
	case engineMySQL:
		cfg, err := mysql.ParseDSN(normalizeMySQLDSN(dsn))
		if err != nil || cfg.DBName == "" || cfg.User == "" {
			return dialInfo{}, coded(CodeDSNInvalid, "database server admin credential is invalid")
		}
		if !strings.HasPrefix(strings.ToLower(cfg.Net), "tcp") {
			if strings.TrimSpace(cfg.Addr) == "" {
				return dialInfo{}, coded(CodeDSNInvalid, "database server admin credential is invalid")
			}
			if err := checkAdminSocket(cfg.Addr); err != nil {
				return dialInfo{}, err
			}
			return dialInfo{Socket: cfg.Addr, User: cfg.User, Database: cfg.DBName}, nil
		}
		host, port, err := net.SplitHostPort(cfg.Addr)
		if err != nil {
			return dialInfo{}, coded(CodeDSNInvalid, "database server admin credential is invalid")
		}
		return dialInfo{Host: host, Port: port, User: cfg.User,
			Database: cfg.DBName, Password: cfg.Passwd}, nil
	case enginePostgres:
		if postgresReadsLocalFile(dsn) {
			return dialInfo{}, coded(CodeDSNInvalid, "database server admin credential is invalid")
		}
		cfg, err := pgx.ParseConfig(strings.TrimSpace(dsn))
		if err != nil || cfg.User == "" || cfg.Port <= 0 {
			return dialInfo{}, coded(CodeDSNInvalid, "database server admin credential is invalid")
		}
		if postgresUsesSocket(cfg) {
			if strings.TrimSpace(cfg.Host) == "" {
				return dialInfo{}, coded(CodeDSNInvalid, "database server admin credential is invalid")
			}
			if err := checkAdminSocket(cfg.Host); err != nil {
				return dialInfo{}, err
			}
			return dialInfo{Socket: cfg.Host, User: cfg.User, Database: cfg.Database}, nil
		}
		return dialInfo{Host: cfg.Host, Port: strconv.Itoa(int(cfg.Port)),
			User: cfg.User, Database: cfg.Database, Password: cfg.Password}, nil
	default:
		return dialInfo{}, coded(CodeEngine, "database server engine is not supported")
	}
}
