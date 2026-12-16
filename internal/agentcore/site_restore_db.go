package agentcore

// P4d-6c: the database half of a site backup restore.
//
// A bundle made with include_db carries databases/manifest.json and one dump
// per bound database (P4d-6b). The site half of the restore is the P3c flow:
// extract, copy the root, apply the configuration and commit a version. This
// file adds the database half around it:
//
//	manifest                   absent -> the old bundle, no database work
//	resolve                   every registry row and every dump is checked before
//	                          anything runs; a missing one is a 409
//	import                    one database_import scope per dump, in manifest
//	                          order, before the root copy and Apply
//	root/apply/commit         unchanged
//	bind                      sp_site_databases rows after the commit
//
// Decisions worth knowing:
//
//   - The manifest names ids and an archive-relative file; it never names a
//     path on this node. Every entry is re-resolved through databaserepo and
//     the staged databases/ directory, and the file is accepted only as
//     databases/<basename> or bare <basename>. A traversal such as
//     ../../etc/shadow is refused with the same 409 as a missing dump.
//   - No DSN is read here. engineRun reads the server's stored credential and
//     stages it for the child exactly as the dump planner does; this file never
//     copies a credential into the manifest, a job payload or a log line.
//   - Imports run before the root copy and before CreatePending: a refused
//     import leaves the site serving its current configuration and root. The
//     databases already imported by earlier iterations are not rolled back —
//     the child keeps each <dump>.safety for an operator, but this round does
//     not replay them. That partial-failure window is the documented
//     simplification.
//   - A binding that already exists is kept. A restore must not overwrite a
//     purpose an operator edited after the backup, and BindSiteDatabase is a
//     create, not an upsert.
//   - A binding failure happens after the site commit, so the answer is a 500
//     that says the site is restored; pretending the whole restore failed would
//     invite a retry of an already applied root and configuration.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"saopanel/internal/core/databaserepo"
	"saopanel/internal/core/rt"
	"saopanel/internal/core/siterepo"
	"saopanel/pkg/protocol"
)

const (
	// codeSiteBackupDatabaseMissing is the 409 of a bundle whose registry row
	// or dump file cannot be resolved. The site has not been touched.
	codeSiteBackupDatabaseMissing = "site_backup_database_missing"
	// msgSiteBackupDatabaseMissing deliberately does not say which half failed:
	// the details carry the database id and the manifest file.
	msgSiteBackupDatabaseMissing = "the backup names a database or a dump that is not on this node"
	// msgSiteBackupDBRestoreFailed covers both a planning error and a refused
	// child; neither changes the site.
	msgSiteBackupDBRestoreFailed = "the site's databases could not be restored; the site was not changed"
	// msgSiteBackupDBBindFailed is the post-commit failure: the site is already
	// restored, only the links are missing.
	msgSiteBackupDBBindFailed = "the site was restored, but its database bindings could not be recorded"

	// siteRestoreDBFrameBuffer is the backlog between the scope relay and the
	// drain, the same size the dump side uses.
	siteRestoreDBFrameBuffer = 64
)

// siteRestoreDBRun starts one import in a scope child. Production is
// Agent.runScopedJob; a test replaces it because a real scope needs the agent
// binary and systemd.
var siteRestoreDBRun = func(a *Agent, ctx context.Context, out chan<- protocol.Frame,
	run protocol.JobRun) protocol.JobResult {
	return a.runScopedJob(ctx, out, run)
}

// siteRestoreDBPlan is one manifest entry resolved against the registry and the
// staging tree. The whole list is built before the first import so a missing
// row or dump refuses the restore with nothing changed.
type siteRestoreDBPlan struct {
	db      databaserepo.Database
	server  databaserepo.Server
	archive string
}

// siteRestoreDBRunPlan is one engine payload and the row it restores.
type siteRestoreDBRunPlan struct {
	plan siteRestoreDBPlan
	run  *protocol.DatabaseRun
}

// planSiteBackupRestoreDatabases reads the manifest and resolves every entry.
// An absent databases/ directory or manifest is the P3c bundle: nil plans, no
// registry requirement, no behaviour change.
func (s *APIServer) planSiteBackupRestoreDatabases(w http.ResponseWriter,
	r *http.Request, rid, stagingDir string) ([]siteRestoreDBPlan, bool) {
	entries, err := readSiteBackupRestoreDBManifest(stagingDir)
	if err != nil {
		s.log.Error("agent api: site restore database manifest", "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"the backup's database manifest is not readable", rid)
		return nil, false
	}
	if len(entries) == 0 {
		return nil, true
	}
	if s.dbrepo == nil {
		writeAPIError(w, http.StatusServiceUnavailable, codeDatabaseUnavailable,
			"the agent database registry is not configured on this node", rid)
		return nil, false
	}
	plans := make([]siteRestoreDBPlan, 0, len(entries))
	for _, entry := range entries {
		plan, ok := s.resolveSiteBackupRestoreDatabase(w, r, rid, stagingDir, entry)
		if !ok {
			return nil, false
		}
		plans = append(plans, plan)
	}
	return plans, true
}

// resolveSiteBackupRestoreDatabase resolves one manifest entry. A missing
// database row, a missing server and a missing or unsafe dump are all the same
// 409: from the caller's side the bundle cannot be restored, and none of them
// touches the site. A store failure is a 500 because the registry, not the
// bundle, is the thing that could not be read.
func (s *APIServer) resolveSiteBackupRestoreDatabase(w http.ResponseWriter,
	r *http.Request, rid, stagingDir string, entry siteBackupDBEntry) (siteRestoreDBPlan, bool) {
	db, err := s.dbrepo.GetDatabase(r.Context(), strings.TrimSpace(entry.DatabaseID))
	if err != nil {
		if errors.Is(err, databaserepo.ErrNotFound) {
			s.writeSiteBackupRestoreDBMissing(w, rid, entry, "database")
		} else {
			s.log.Error("agent api: site restore database lookup",
				"database", entry.DatabaseID, "err", err)
			writeAPIError(w, http.StatusInternalServerError, "internal",
				"cannot read the database registry", rid)
		}
		return siteRestoreDBPlan{}, false
	}
	srv, err := s.dbrepo.GetServer(r.Context(), db.ServerID)
	if err != nil {
		if errors.Is(err, databaserepo.ErrNotFound) {
			s.writeSiteBackupRestoreDBMissing(w, rid, entry, "server")
		} else {
			s.log.Error("agent api: site restore database server lookup",
				"database", db.ID, "server", db.ServerID, "err", err)
			writeAPIError(w, http.StatusInternalServerError, "internal",
				"cannot read the database registry", rid)
		}
		return siteRestoreDBPlan{}, false
	}
	archive, err := siteBackupRestoreDatabaseArchive(stagingDir, entry.File)
	if err != nil {
		s.log.Warn("agent api: site restore database dump",
			"database", db.ID, "file", entry.File, "err", err)
		s.writeSiteBackupRestoreDBMissing(w, rid, entry, "archive")
		return siteRestoreDBPlan{}, false
	}
	return siteRestoreDBPlan{db: db, server: srv, archive: archive}, true
}

// writeSiteBackupRestoreDBMissing answers the one 409 this file raises before
// any import. reason names the half that could not be resolved for the log and
// the panel; the code stays stable for every half.
func (s *APIServer) writeSiteBackupRestoreDBMissing(w http.ResponseWriter, rid string,
	entry siteBackupDBEntry, reason string) {
	writeAPIErrorDetails(w, http.StatusConflict, codeSiteBackupDatabaseMissing,
		msgSiteBackupDatabaseMissing, rid, map[string]any{
			"database": entry.DatabaseID,
			"file":     entry.File,
			"reason":   reason,
		})
}

// readSiteBackupRestoreDBManifest reads databases/manifest.json from the
// staging tree. Absence is the old bundle, not an error; a present manifest
// with an unknown format is refused rather than guessed.
func readSiteBackupRestoreDBManifest(stagingDir string) ([]siteBackupDBEntry, error) {
	path := filepath.Join(stagingDir, siteBackupDBSourceName, siteBackupDBManifestName)
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("site restore database manifest: %w", err)
	}
	var manifest siteBackupDBManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return nil, fmt.Errorf("site restore database manifest: %w", err)
	}
	// Format 0 is a manifest written without the field (a hand-built one);
	// its entries have the same shape, so it is accepted. A later non-zero
	// format is refused rather than guessed.
	if manifest.Format != 0 && manifest.Format != siteBackupDBManifestFormat {
		return nil, fmt.Errorf("site restore database manifest: format %d is not %d",
			manifest.Format, siteBackupDBManifestFormat)
	}
	return manifest.Databases, nil
}

// errSiteBackupRestoreDBPath marks a manifest path that is not one file name
// under databases/. It is not exported: the wire answer is the same 409.
var errSiteBackupRestoreDBPath = errors.New(
	"the manifest dump path is not databases/<basename>")

// siteBackupRestoreDatabaseArchive resolves one manifest file inside the
// staged databases/ directory. The manifest is data from an archive, so its
// path is never joined as written: the accepted shape is databases/<one-name>
// (the dump's own spelling) or a bare <one-name>. Any other segment, a leading
// separator or a backslash path is refused, and the resolved file must still
// be inside the extracted tree. A symlink or a directory is not a dump.
func siteBackupRestoreDatabaseArchive(stagingDir, file string) (string, error) {
	raw := strings.TrimSpace(file)
	if raw == "" || strings.ContainsRune(raw, 0) || filepath.IsAbs(raw) {
		return "", errSiteBackupRestoreDBPath
	}
	// Archive paths use '/'; a backslash is a separator in some tar writers and
	// is normalized before the one-segment check.
	slash := strings.ReplaceAll(raw, `\`, "/")
	clean := path.Clean(slash)
	if clean != slash {
		return "", errSiteBackupRestoreDBPath
	}
	name := clean
	if strings.HasPrefix(clean, siteBackupDBSourceName+"/") {
		name = strings.TrimPrefix(clean, siteBackupDBSourceName+"/")
	}
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return "", errSiteBackupRestoreDBPath
	}
	dir := filepath.Join(stagingDir, siteBackupDBSourceName)
	archive := filepath.Join(dir, name)
	info, err := os.Lstat(archive)
	if err != nil {
		return "", fmt.Errorf("site restore database dump %q: %w", name, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("site restore database dump %q is not a regular file", name)
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", errSiteBackupRestoreDBPath
	}
	realArchive, err := filepath.EvalSymlinks(archive)
	if err != nil {
		return "", errSiteBackupRestoreDBPath
	}
	if !databaseArchiveWithin(realDir, realArchive) {
		return "", errSiteBackupRestoreDBPath
	}
	return realArchive, nil
}

// importSiteRestoreDatabases is the handler's P4d-6c block: resolve every
// entry, build every payload, then run the imports. A refusal returns nil and
// the caller stops; nothing has touched the site.
func (s *APIServer) importSiteRestoreDatabases(w http.ResponseWriter, r *http.Request,
	rid, stagingDir string) ([]siteRestoreDBPlan, bool) {
	plans, ok := s.planSiteBackupRestoreDatabases(w, r, rid, stagingDir)
	if !ok {
		return nil, false
	}
	runs, cleanup, ok := s.buildSiteRestoreDBRuns(w, rid, plans)
	if !ok {
		return nil, false
	}
	imported := s.runSiteRestoreDBRuns(w, r, rid, runs)
	cleanup()
	if !imported {
		return nil, false
	}
	return plans, true
}

// buildSiteRestoreDBRuns turns every resolved plan into the child payload. All
// payloads are built before the first run, so a missing import client, a bad
// stored DSN or an unsupported engine fails before any database is touched.
// The returned cleanup releases every staged credential.
func (s *APIServer) buildSiteRestoreDBRuns(w http.ResponseWriter, rid string,
	plans []siteRestoreDBPlan) ([]siteRestoreDBRunPlan, func(), bool) {
	noop := func() {}
	if len(plans) == 0 {
		return nil, noop, true
	}
	dumper := newDatabaseDumper(s.dbrepo, s.agent.opts.Root)
	runs := make([]siteRestoreDBRunPlan, 0, len(plans))
	cleanups := make([]func(), 0, len(plans))
	cleanupAll := func() {
		for _, cleanup := range cleanups {
			cleanup()
		}
	}
	for _, plan := range plans {
		run, cleanup, err := dumper.engineRun(plan.server, plan.db, plan.archive)
		if err == nil {
			// The shared restore payload rewrites the dump verb into a restore:
			// the same credential, the staged dump as Archive and the
			// pre-restore dump next to it. It also resolves ImportBin.
			err = dumper.restorePayload(plan.server, run, plan.archive)
		}
		if err != nil {
			cleanup()
			cleanupAll()
			s.log.Error("agent api: site restore database payload",
				"database", plan.db.ID, "err", err)
			writeAPIErrorDetails(w, http.StatusInternalServerError, codeSiteBackupDBFailed,
				msgSiteBackupDBRestoreFailed, rid, map[string]any{"database": plan.db.ID})
			return nil, noop, false
		}
		cleanups = append(cleanups, cleanup)
		runs = append(runs, siteRestoreDBRunPlan{plan: plan, run: run})
	}
	return runs, cleanupAll, true
}

// runSiteRestoreDBRuns executes the imports one at a time and stops at the
// first refusal. The child's message stays in the log: it can name a host or a
// client, and the wire only needs the stable code and the database id.
func (s *APIServer) runSiteRestoreDBRuns(w http.ResponseWriter, r *http.Request,
	rid string, runs []siteRestoreDBRunPlan) bool {
	for _, item := range runs {
		res := s.runSiteRestoreDBImport(r.Context(), item.run)
		if res.OK {
			continue
		}
		msg := res.Msg
		if msg == "" {
			msg = "database restore failed"
		}
		s.log.Error("agent api: site restore database import",
			"database", item.plan.db.ID, "msg", msg)
		writeAPIErrorDetails(w, http.StatusInternalServerError, codeSiteBackupDBFailed,
			msgSiteBackupDBRestoreFailed, rid, map[string]any{"database": item.plan.db.ID})
		return false
	}
	return true
}

// runSiteRestoreDBImport drains the child's frames while the scope runs, the
// same shape the site backup dump uses. Frames are discarded: a site restore
// has no job row to feed, and an import line must not leak a connection detail
// into a log.
func (s *APIServer) runSiteRestoreDBImport(ctx context.Context,
	run *protocol.DatabaseRun) protocol.JobResult {
	out := make(chan protocol.Frame, siteRestoreDBFrameBuffer)
	done := rt.Go("agent.site.restore.database", func(context.Context) {
		for range out {
		}
	})
	res := siteRestoreDBRun(s.agent, ctx, out, protocol.JobRun{
		ID: "job_" + randomID(), Kind: string(KindDatabaseImport), Database: run,
	})
	close(out)
	<-done
	return res
}

// bindSiteRestoreDatabases records the manifest's links after the site commit.
// An existing binding is left as it is; the first store error stops the loop,
// but the site row and its bytes are already the restored ones, which is what
// the 500's message says.
func (s *APIServer) bindSiteRestoreDatabases(w http.ResponseWriter, r *http.Request,
	rid, siteID string, plans []siteRestoreDBPlan) bool {
	if len(plans) == 0 {
		return true
	}
	repo := s.siteDatabaseRepo()
	// The site is already committed: a client that disconnected must not leave
	// the links unwritten just because its request context was cancelled.
	ctx := context.WithoutCancel(r.Context())
	for _, plan := range plans {
		err := repo.BindSiteDatabase(ctx, siteID, plan.db.ID, plan.db.ServerID, "")
		switch {
		case err == nil:
		case errors.Is(err, siterepo.ErrExists):
			// A restore never overwrites the purpose an operator set later.
		default:
			s.log.Error("agent api: site restore database binding",
				"site", siteID, "database", plan.db.ID, "err", err)
			writeAPIError(w, http.StatusInternalServerError, "internal",
				msgSiteBackupDBBindFailed, rid)
			return false
		}
	}
	return true
}
