package database

// One-click management for a server the panel installed itself.
//
// Enabling management by hand means pasting an admin DSN, and the first thing an
// operator does after installing the store's mariadb app is exactly that. When
// the source points at this machine and the store has installed a packaged
// server, the panel already knows where it listens: the socket under
// paths.RunDir(). This file is that knowledge and nothing else — discovery fails
// with a code that says why, and the admin DSN is built by the same parser that
// reads it back later.

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	mysql "github.com/go-sql-driver/mysql"

	"saopanel/internal/paths"
)

// InstalledApp is what the database module needs to know about one application
// the store installed: which one, and what it provides.
type InstalledApp struct {
	ID           string
	Capabilities []string
}

// LocalApps answers "what has the app store installed on this host?".
//
// An interface, like the site module's Queryer, for two reasons: modules never
// import each other, and the discovery rules are worth testing without a store,
// a table or a job.
type LocalApps interface {
	Installed(ctx context.Context) ([]InstalledApp, error)
}

// LocalAppsFunc adapts a function to LocalApps, so the composition root can
// answer with a closure instead of a type of its own.
type LocalAppsFunc func(ctx context.Context) ([]InstalledApp, error)

// Installed implements LocalApps.
func (f LocalAppsFunc) Installed(ctx context.Context) ([]InstalledApp, error) { return f(ctx) }

// localEngine is how one engine is reached when the panel installed it: the
// capabilities whose presence makes an app a provider, the socket file under
// <RunDir>/<app-id>/, and the account the server starts with.
type localEngine struct {
	Capabilities []string
	Engine       string
	SocketFile   string // empty when the socket directory is the address
	User         string
	Database     string
}

// localEngines is the contract with the app packages this panel ships. The
// capability names are the ones the store's own requirements use (php83_fpm,
// web-server, mysql); the socket directory is named after the app because that
// is where a package puts its own run files.
var localEngines = []localEngine{
	{Capabilities: []string{"mysql", "mariadb"}, Engine: engineMySQL,
		SocketFile: "mysqld.sock", User: "root", Database: "mysql"},
	{Capabilities: []string{"postgres", "postgresql"}, Engine: enginePostgres,
		User: "postgres", Database: "postgres"},
}

// localProvider is the installed app that provides one engine, plus where it
// listens. The app id is part of the socket path, so it is checked as a path
// component before it becomes one.
type localProvider struct {
	AppID string
	localEngine
}

// appIDRE is the shape an app directory may have.
var appIDRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// socketPath is the address the packaged app listens on.
func (p localProvider) socketPath() string {
	dir := filepath.Join(paths.RunDir(), p.AppID)
	if p.SocketFile == "" {
		return dir
	}
	return filepath.Join(dir, p.SocketFile)
}

// listening reports whether the packaged server is there: a socket file for
// MariaDB/MySQL, the socket directory for PostgreSQL. Nothing is connected to
// here; a stale socket still fails loudly at the admin handshake.
func (p localProvider) listening() bool {
	fi, err := os.Stat(p.socketPath())
	if err != nil {
		return false
	}
	if p.SocketFile == "" {
		return fi.IsDir()
	}
	return fi.Mode()&os.ModeSocket != 0
}

// localProviderFor picks the installed app that provides this engine. The list
// is sorted first so two providers cannot make the answer depend on row order.
func localProviderFor(engine string, apps []InstalledApp) (localProvider, error) {
	for _, want := range localEngines {
		if want.Engine != engine {
			continue
		}
		if provider, ok := pickProvider(want, apps); ok {
			return provider, nil
		}
		return localProvider{}, coded(CodeLocalAdminUnavailable,
			"no installed app provides "+want.Capabilities[0]+" on this machine; install the "+
				"packaged server from the app store, or enable management with an admin dsn")
	}
	return localProvider{}, coded(CodeLocalAdminUnavailable, "database engine is not supported")
}

func pickProvider(want localEngine, apps []InstalledApp) (localProvider, bool) {
	sorted := append([]InstalledApp{}, apps...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	for _, app := range sorted {
		// An id that is not a plain name cannot become a path component, and an
		// app that does not announce the capability is not the server.
		if !appIDRE.MatchString(app.ID) || !providesAny(app.Capabilities, want.Capabilities) {
			continue
		}
		return localProvider{AppID: app.ID, localEngine: want}, true
	}
	return localProvider{}, false
}

func providesAny(have, want []string) bool {
	for _, w := range want {
		for _, h := range have {
			if strings.EqualFold(strings.TrimSpace(h), w) {
				return true
			}
		}
	}
	return false
}

// localHost reports the addresses that mean "this machine". Everything else is
// an external database, and there the read-only default has to stand.
func localHost(host string) bool {
	switch strings.ToLower(strings.TrimSpace(host)) {
	case "127.0.0.1", "::1", "localhost":
		return true
	}
	return false
}

// discoverLocalServer answers both questions at once: does the source point at
// this machine, and is a packaged server actually listening here.
func (m *Module) discoverLocalServer(ctx context.Context, src Source) (localProvider, error) {
	info, err := remoteDialInfo(src.Engine, src.DSNRedacted)
	if err != nil {
		return localProvider{}, coded(CodeLocalAdminUnavailable,
			"cannot tell which host this source points at; enable management with an admin dsn")
	}
	if !localHost(info.Host) {
		return localProvider{}, coded(CodeLocalAdminUnavailable,
			"source host "+info.Host+" is not this machine; enable management with an admin dsn")
	}
	if m.deps.LocalApps == nil {
		return localProvider{}, coded(CodeLocalAdminUnavailable, "this panel cannot read the app store")
	}
	apps, err := m.deps.LocalApps.Installed(ctx)
	if err != nil {
		return localProvider{}, coded(CodeLocalAdminUnavailable, "cannot read the installed apps")
	}
	provider, err := localProviderFor(src.Engine, apps)
	if err != nil {
		return localProvider{}, err
	}
	if !provider.listening() {
		return localProvider{}, coded(CodeLocalAdminUnavailable,
			provider.AppID+" is installed but "+provider.socketPath()+
				" is not the socket it should listen on; is the app running?")
	}
	return provider, nil
}

// localAdminSpec builds the admin session for one packaged server. The DSN is
// parsed by the function that will read it back later, so this file cannot write
// a secret that openAdminSession then refuses.
func localAdminSpec(provider localProvider) (remoteSpec, error) {
	if provider.Engine == enginePostgres {
		raw := "postgres://" + provider.User + "@/" + provider.Database +
			"?host=" + url.QueryEscape(provider.socketPath())
		return parseAdminDSN(provider.Engine, raw)
	}
	cfg := mysql.NewConfig()
	cfg.Net = "unix"
	cfg.Addr = provider.socketPath()
	cfg.User = provider.User
	cfg.DBName = provider.Database
	return parseAdminDSN(provider.Engine, cfg.FormatDSN())
}

// EnableLocalManagement is the one-click gate: same gate as EnableManagement,
// with the admin DSN found on this machine instead of typed by the operator.
func (m *Module) EnableLocalManagement(ctx context.Context, id, confirm string) (Source, error) {
	src, err := m.managementGate(ctx, id, confirm)
	if err != nil {
		return Source{}, err
	}
	if src.Engine == engineSQLite {
		return m.enableSQLiteManagement(ctx, src, "")
	}
	provider, err := m.discoverLocalServer(ctx, src)
	if err != nil {
		m.audit(ctx, "database.management_enable", src.ID, src.Engine,
			map[string]any{"auto": true, "error": codeOf(err)})
		return Source{}, err
	}
	spec, err := localAdminSpec(provider)
	if err != nil {
		m.audit(ctx, "database.management_enable", src.ID, src.Engine,
			map[string]any{"auto": true, "error": codeOf(err)})
		return Source{}, err
	}
	m.audit(ctx, "database.management_enable", src.ID, src.Engine, map[string]any{
		"auto": true, "app": provider.AppID, "socket": provider.socketPath(),
	})
	return m.enableRemoteManagement(ctx, src, spec)
}
