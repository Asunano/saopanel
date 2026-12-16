package agentcore

// P9-2 §3.1.1: where an installed database engine listens. Split from
// db_program_register.go because that file is the row/secret lifecycle and this
// one is discovery: the run-slot and data-directory scans, the wait after an
// install, and the per-engine socket naming.
//
// Nothing here changes the engine: a missing socket is a normal answer (a
// stopped engine has none), and the manifest port is the fallback the card can
// still show.

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/core/databaserepo"
)

// databaseProgramEndpoint is where one engine listens. MariaDB has a socket
// file; PostgreSQL has a socket directory and a port-named file inside it. Both
// also answer TCP on loopback in the usual package, so the TCP form is kept as
// a candidate even when a socket was found.
type databaseProgramEndpoint struct {
	engine     databaserepo.Engine
	socketFile string
	socketDir  string
	host       string
	port       int
}

// listen is the registry's `listen` value: the socket path when the engine has
// one (the card shows it as the socket), else loopback:port, else empty.
func (e databaseProgramEndpoint) listen() string {
	if e.socketFile != "" {
		return e.socketFile
	}
	if e.port > 0 {
		return e.host + ":" + strconv.Itoa(e.port)
	}
	return ""
}

// programEndpoint discovers the engine's listen address. The socket is looked
// for in the run slot P9 uses (<run>/<app id>) and in the app's data directory,
// because both are conventions real packages follow. A stopped engine has no
// socket; the port from the manifest is then the only honest answer.
func (r *databaseProgramRegistrar) programEndpoint(ctx context.Context,
	app manifest.Manifest, engine databaserepo.Engine, wait bool) databaseProgramEndpoint {
	port := databaseProgramPort(app, engine)
	endpoint := databaseProgramEndpoint{engine: engine, host: "127.0.0.1", port: port}
	if wait {
		path, ok := r.waitProgramSocket(ctx, app.ID, engine)
		if !ok {
			return endpoint
		}
		return endpoint.withSocket(path)
	}
	if path, ok := scanDatabaseProgramSocket(r.socketDirs(app.ID), engine); ok {
		return endpoint.withSocket(path)
	}
	return endpoint
}

// socketDirs are the two conventional places an engine creates its socket.
func (r *databaseProgramRegistrar) socketDirs(id string) []string {
	return []string{filepath.Join(r.runDir, id), filepath.Join(r.root, "data", id)}
}

// withSocket fills the socket fields of one endpoint. PostgreSQL's socket is a
// file inside a directory whose port is part of the name.
func (e databaseProgramEndpoint) withSocket(path string) databaseProgramEndpoint {
	if e.engine == databaserepo.EnginePostgreSQL {
		e.socketDir = filepath.Dir(path)
		if parsed, err := strconv.Atoi(strings.TrimPrefix(filepath.Base(path), ".s.PGSQL.")); err == nil {
			e.port = parsed
		}
		return e
	}
	e.socketFile = path
	return e
}

// waitProgramSocket polls the two conventional directories until the engine's
// socket appears or the window closes. A missing socket is not an error.
func (r *databaseProgramRegistrar) waitProgramSocket(ctx context.Context,
	id string, engine databaserepo.Engine) (string, bool) {
	dirs := r.socketDirs(id)
	deadline := r.now().Add(r.socketWait)
	for {
		if path, ok := scanDatabaseProgramSocket(dirs, engine); ok {
			return path, true
		}
		if r.socketWait <= 0 || !r.now().Before(deadline) || ctx.Err() != nil {
			return "", false
		}
		if !sleepDatabaseProgramPoll(ctx) {
			return "", false
		}
	}
}

// sleepDatabaseProgramPoll waits one poll interval, and reports false when the
// job was cancelled meanwhile.
func sleepDatabaseProgramPoll(ctx context.Context) bool {
	timer := time.NewTimer(databaseProgramSocketPoll)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// scanDatabaseProgramSocket finds the engine's socket in one of dirs. The scan
// is alphabetical and bounded, so a stray file cannot make it slow or random.
func scanDatabaseProgramSocket(dirs []string, engine databaserepo.Engine) (string, bool) {
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		names := make([]string, 0, len(entries))
		for i, entry := range entries {
			if i >= databaseProgramDirMaxEntries {
				break
			}
			if !entry.IsDir() {
				names = append(names, entry.Name())
			}
		}
		sort.Strings(names)
		if path, ok := pickDatabaseProgramSocket(dir, names, engine); ok {
			return path, true
		}
	}
	return "", false
}

// pickDatabaseProgramSocket is the per-engine name rule. MariaDB's packaged
// socket is mysqld.sock (any other *.sock is accepted after it); PostgreSQL's
// is .s.PGSQL.<port>.
func pickDatabaseProgramSocket(dir string, names []string, engine databaserepo.Engine) (string, bool) {
	if engine == databaserepo.EnginePostgreSQL {
		for _, name := range names {
			if strings.HasPrefix(name, ".s.PGSQL.") {
				return filepath.Join(dir, name), true
			}
		}
		return "", false
	}
	preferred := []string{"mysqld.sock", "mysql.sock"}
	for _, want := range preferred {
		for _, name := range names {
			if name == want {
				return filepath.Join(dir, name), true
			}
		}
	}
	for _, name := range names {
		if strings.HasSuffix(name, ".sock") {
			return filepath.Join(dir, name), true
		}
	}
	return "", false
}

// databaseProgramPort is the manifest's first declared port, or the engine's
// well-known port. A package that binds only a socket never reaches TCP: the
// candidates that use this port simply fail to connect and are skipped.
func databaseProgramPort(app manifest.Manifest, engine databaserepo.Engine) int {
	if len(app.Ports) > 0 && app.Ports[0] > 0 && app.Ports[0] <= 65535 {
		return app.Ports[0]
	}
	if engine == databaserepo.EnginePostgreSQL {
		return 5432
	}
	return 3306
}
