package agentcore

// P9-2 §3.1.1: the database page's primary model. A program is an app-store
// install of MariaDB or PostgreSQL, not a registry row: the ledger owns its
// state and the registry only supplies the admin connection when one is linked.
//
// This file owns the two reads. Program lifecycle is the app surface
// (/v1/apps/{id}/{action}) and core management is the registry surface
// (/v1/database/servers/...); neither is duplicated here. The programme read is
// deliberately tolerant: a missing manifest directory, an unlinked server or a
// data tree the process cannot read degrade one field, never the whole list.
//
// Data size is a bounded walk. A production data directory can hold millions of
// files, and a page refresh is not a reason to spend a minute in syscalls, so
// the walk stops after databaseProgramSizeMaxEntries and reports what it saw.
// Uptime comes from the ledger row's updated_at because the ledger records
// state transitions, not process start; the DTO says so (§ database_programs.go).

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/core/appstorerepo"
	"saopanel/internal/core/databaserepo"
	"saopanel/pkg/agentapi"
)

const (
	// databaseProgramSizeMaxEntries bounds one card's data-size walk.
	databaseProgramSizeMaxEntries = 200000
	codeDatabaseProgramNotFound   = "database_program_not_found"
	msgDatabaseProgramNotFound    = "no installed database program with that id exists on this node"
)

// databaseProgramEngines maps an app id/name to the registry engine it manages.
// The app store's manifests are external packages, so classification cannot be
// a manifest field this repository controls; the product name in the id or
// display name is the stable, documented signal ("mariadb", "postgresql").
func databaseProgramEngine(id, name string) string {
	lower := strings.ToLower(strings.TrimSpace(id + " " + name))
	// Browser clients carry the engine name too (phpMyAdmin, pgAdmin, MySQL
	// Workbench); they manage a server, they are not one.
	for _, client := range []string{"phpmyadmin", "pgadmin", "adminer", "workbench"} {
		if strings.Contains(lower, client) {
			return ""
		}
	}
	switch {
	case strings.Contains(lower, "mariadb"), strings.Contains(lower, "mysql"):
		return string(databaserepo.EngineMariaDB)
	case strings.Contains(lower, "postgres"):
		return string(databaserepo.EnginePostgreSQL)
	default:
		return ""
	}
}

// routeDatabasePrograms: GET the list, GET one item by app id, and POST the one
// action a program owns here — initializing its admin connection. Everything
// else about the program (start/stop/restart/uninstall) is the app lifecycle
// route; this surface never pretends to be a second lifecycle.
func (s *APIServer) routeDatabasePrograms(w http.ResponseWriter, r *http.Request, rid string, segs []string) {
	switch {
	case len(segs) == 1:
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeMethodNotAllowed(w, rid, "GET, HEAD")
			return
		}
		s.handleDatabaseProgramList(w, r, rid)
	case len(segs) == 2:
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeMethodNotAllowed(w, rid, "GET, HEAD")
			return
		}
		s.handleDatabaseProgramGet(w, r, rid, segs[1])
	case len(segs) == 3 && segs[2] == databaseProgramAdminConnectionRoute:
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, rid, http.MethodPost)
			return
		}
		s.routeDatabaseProgramAction(w, r, rid, segs[1])
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	}
}

// handleDatabaseProgramList answers GET /v1/database/programs.
func (s *APIServer) handleDatabaseProgramList(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.appStoreReady(w, rid) {
		return
	}
	items, err := s.databasePrograms(r.Context())
	if err != nil {
		s.log.Error("agent api: list database programs failed", "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot read the installed app ledger", rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: agentapi.DatabaseProgramList{Items: items}, RequestID: rid,
	})
}

// handleDatabaseProgramGet answers GET /v1/database/programs/{id}. The id is the
// app id, so a path outside the ledger is 404 database_program_not_found.
func (s *APIServer) handleDatabaseProgramGet(w http.ResponseWriter, r *http.Request, rid, id string) {
	if !s.appStoreReady(w, rid) {
		return
	}
	items, err := s.databasePrograms(r.Context())
	if err != nil {
		s.log.Error("agent api: read database program "+id+" failed", "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot read the installed app ledger", rid)
		return
	}
	for _, item := range items {
		if item.ID == id {
			writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
				OK: true, Data: item, RequestID: rid,
			})
			return
		}
	}
	writeAPIError(w, http.StatusNotFound, codeDatabaseProgramNotFound, msgDatabaseProgramNotFound, rid)
}

// databasePrograms joins the ledger, the manifest directory and the registry.
// The ledger is the source of truth for what is installed; a catalogue entry
// without a ledger row is not a program (it is not installed yet).
func (s *APIServer) databasePrograms(ctx context.Context) ([]agentapi.DatabaseProgram, error) {
	rows, err := s.apps.List(ctx)
	if err != nil {
		return nil, err
	}
	manifests := s.databaseProgramManifests()
	servers := s.databaseProgramServers(ctx)
	items := make([]agentapi.DatabaseProgram, 0, len(rows))
	for _, rec := range rows {
		m := manifests[rec.ID]
		engine := databaseProgramEngine(rec.ID, m.Name)
		if engine == "" {
			continue
		}
		items = append(items, s.databaseProgram(ctx, rec, m, engine, servers))
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items, nil
}

// databaseProgramManifests reads the packaged manifests once per list. A missing
// directory is normal (a checkout or a test node has no packages): the ledger
// still classifies by id, and ports stay empty.
func (s *APIServer) databaseProgramManifests() map[string]manifest.Manifest {
	out := map[string]manifest.Manifest{}
	dir := filepath.Join(agentRoot(s.agent.opts), "share", "manifests")
	list, err := manifest.LoadDir(dir)
	if err != nil {
		return out
	}
	for _, m := range list {
		out[m.ID] = m
	}
	return out
}

// databaseProgramServers is the registry read. A node without a registry has no
// linked servers, which is not an error for the program list.
func (s *APIServer) databaseProgramServers(ctx context.Context) []databaserepo.Server {
	if s.dbrepo == nil {
		return nil
	}
	rows, err := s.dbrepo.ListServers(ctx)
	if err != nil {
		return nil
	}
	return rows
}

// databaseProgram builds one card. The linked server is matched by engine and
// then by app id: the node manages at most one program instance per engine,
// and an adopted/readonly external row must never displace the managed
// program's server.
func (s *APIServer) databaseProgram(ctx context.Context, rec appstorerepo.Record,
	m manifest.Manifest, engine string, servers []databaserepo.Server) agentapi.DatabaseProgram {
	server := matchDatabaseProgramServer(servers, engine, rec.ID)
	name := m.Name
	if strings.TrimSpace(name) == "" {
		name = rec.ID
	}
	ports := databaseProgramPorts(m)
	item := agentapi.DatabaseProgram{
		ID: rec.ID, Name: name, Engine: engine, Version: rec.Version,
		State: string(rec.State), Unit: rec.Unit, Message: rec.Message,
		Ports: ports,
	}
	if m.Runtime.DataDir {
		item.DataDir = filepath.Join(agentRoot(s.agent.opts), "data", rec.ID)
	} else if dir := filepath.Join(agentRoot(s.agent.opts), "data", rec.ID); dirExists(dir) {
		item.DataDir = dir
	}
	if item.DataDir != "" {
		item.DataSizeBytes = databaseProgramDataSize(item.DataDir)
	}
	if rec.State == appstorerepo.Running && !rec.UpdatedAt.IsZero() {
		if up := s.now().UTC().Sub(rec.UpdatedAt); up > 0 {
			item.UptimeSeconds = int64(up.Seconds())
		}
	}
	if server != nil {
		item.ServerID = server.ID
		item.Listen = server.Listen
		if strings.HasPrefix(strings.TrimSpace(server.Listen), "/") {
			item.Socket = strings.TrimSpace(server.Listen)
		}
		item.BackupCount = s.databaseProgramBackupCount(ctx, server.ID)
		// "ready" means the row's secret file is there, not merely that the
		// column holds a reference: a moved or deleted file is the same
		// management outage as no credential at all, and the card must offer
		// the initialize action for it.
		if strings.TrimSpace(server.SecretRef) != "" && s.dbsecrets != nil && s.dbsecrets.Has(server.ID) {
			item.AdminConnection = "ready"
		} else {
			item.AdminConnection = "required"
		}
	}
	item.UpdatedAt = rec.UpdatedAt
	return item
}

// databaseProgramPorts merges the manifest's top-level ports and its per-unit
// ports into one sorted, de-duplicated list.
func databaseProgramPorts(m manifest.Manifest) []int {
	seen := map[int]bool{}
	out := make([]int, 0, len(m.Ports))
	add := func(list []int) {
		for _, port := range list {
			if port > 0 && port <= 65535 && !seen[port] {
				seen[port] = true
				out = append(out, port)
			}
		}
	}
	add(m.Ports)
	for _, svc := range m.Services {
		add(svc.Ports)
	}
	sort.Ints(out)
	return out
}

// matchDatabaseProgramServer prefers the row whose id (then name) is the app id,
// then a managed row, then the first row of that engine.
func matchDatabaseProgramServer(servers []databaserepo.Server, engine, appID string) *databaserepo.Server {
	var engineRows []databaserepo.Server
	for i := range servers {
		if string(servers[i].Engine) != engine {
			continue
		}
		row := servers[i]
		if row.ID == appID || row.Name == appID {
			return &row
		}
		engineRows = append(engineRows, row)
	}
	for i := range engineRows {
		if engineRows[i].ManagementMode == databaserepo.ManagementManaged {
			return &engineRows[i]
		}
	}
	if len(engineRows) > 0 {
		return &engineRows[0]
	}
	return nil
}

// databaseProgramBackupCount sums the catalogued dumps of one server's schemas.
// A registry read failure reports zero rather than failing the card.
func (s *APIServer) databaseProgramBackupCount(ctx context.Context, serverID string) int {
	if s.dbrepo == nil {
		return 0
	}
	dbs, err := s.dbrepo.ListDatabases(ctx, serverID)
	if err != nil {
		return 0
	}
	total := 0
	for _, db := range dbs {
		backups, err := s.dbrepo.ListBackups(ctx, db.ID)
		if err != nil {
			continue
		}
		total += len(backups)
	}
	return total
}

// databaseProgramDataSize walks one data directory without following symlinks.
// An unreadable entry is skipped: a permission problem on one file must not
// blank the card.
func databaseProgramDataSize(dir string) int64 {
	var total int64
	entries := 0
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return fs.SkipAll
			}
			return nil
		}
		entries++
		if entries > databaseProgramSizeMaxEntries {
			return fs.SkipAll
		}
		if d.Type().IsRegular() {
			if info, infoErr := d.Info(); infoErr == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

// dirExists reports whether path is a directory. A stat failure is "no", which
// keeps the card's data_dir empty instead of claiming a path that is gone.
func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
