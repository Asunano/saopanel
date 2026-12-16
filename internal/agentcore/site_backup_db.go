package agentcore

// P4d-6b: include_db for POST /v1/sites/{id}/backups. The archive is still the
// synchronous P3c bundle; this file adds one optional root, databases/, built
// from the site's sp_site_databases bindings before tar runs.
//
// Decisions:
//
//   - A dump failure fails the whole backup. The caller asked for a bundle with
//     its databases, and a ready row over a file-only archive would silently
//     drop data. Nothing is recorded and the scratch tree is removed.
//   - include_db with no bindings still succeeds. The manifest is written with
//     an empty list, so the archive says "asked, nothing bound" instead of
//     leaving the caller to guess.
//   - The database row and its server are always resolved through
//     databaserepo. A binding is a link without a foreign key; a link to a row
//     that no longer exists is refused rather than skipped.
//   - Every dump path is state/work/site-db-<site>/<safe-db-id>.sql. The name
//     is sanitized and, when sanitizing changed it, carries a short digest of
//     the original id so two ids cannot collapse into one file.
//   - The manifest carries ids, the display name, the engine, the archive
//     entry, size and sha256. It never carries a DSN, a user or a password:
//     those live in the server's 0600 secret file and stay there.
//
// Restore-side import is a later round; this file only produces the archive.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/archive"
	"saopanel/internal/core/rt"
	"saopanel/pkg/protocol"
)

const (
	// siteBackupDBSourceName is the archive root and the temporary directory
	// name a restore will look for.
	siteBackupDBSourceName = "databases"
	// siteBackupDBManifestName is the list of dumps inside databases/.
	siteBackupDBManifestName = "manifest.json"
	// siteBackupDBManifestFormat lets a later restore refuse a layout it does
	// not understand instead of guessing.
	siteBackupDBManifestFormat = 1
	siteBackupDBDirPrefix      = "site-db-"
	siteBackupDBDirMode        = 0o700
	siteBackupDBFileMode       = 0o600
	siteBackupDBFrameBuffer    = 64

	codeSiteBackupDBFailed = "site_backup_database_failed"
	msgSiteBackupDBFailed  = "the site's databases could not be dumped; the backup was not created"
)

// siteBackupCreateBody is the optional POST body. Empty (or absent) JSON means
// IncludeDB false, which is the P3c behaviour.
type siteBackupCreateBody struct {
	IncludeDB bool `json:"include_db"`
}

// siteBackupDBEntry is one line of databases/manifest.json. The file is
// relative to the archive root ("databases/<name>"), so a reader can open it
// without knowing the temporary directory the dump was made in.
type siteBackupDBEntry struct {
	DatabaseID string `json:"database_id"`
	ServerID   string `json:"server_id"`
	Name       string `json:"name"`
	Engine     string `json:"engine"`
	File       string `json:"file"`
	SizeBytes  int64  `json:"size"`
	SHA256     string `json:"sha256"`
}

type siteBackupDBManifest struct {
	Format    int                 `json:"format"`
	Databases []siteBackupDBEntry `json:"databases"`
}

// siteBackupDBBundle is one prepared databases/ root. cleanup removes the
// scratch tree after tar copied it; a failure inside preparation cleans it
// before returning.
type siteBackupDBBundle struct {
	source   archive.Source
	included bool
	message  string
	cleanup  func()
}

// siteBackupDBRun starts one included dump in a scope child. Production is
// Agent.runScopedJob; a test replaces it because a real scope needs the agent
// binary and systemd.
var siteBackupDBRun = func(a *Agent, ctx context.Context, out chan<- protocol.Frame,
	run protocol.JobRun) protocol.JobResult {
	return a.runScopedJob(ctx, out, run)
}

// decodeSiteBackupCreateBody reads the optional JSON body. An absent or
// whitespace-only body is valid and means "no databases"; a malformed body is
// 422, exactly like the other optional site action bodies.
func decodeSiteBackupCreateBody(w http.ResponseWriter, r *http.Request, rid string) (bool, bool) {
	if r.Body == nil || r.ContentLength == 0 {
		return false, true
	}
	if r.ContentLength > siteCreateBodyMaxBytes {
		writePayloadTooLarge(w, rid, "request body exceeds the JSON endpoint limit")
		return false, false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, siteCreateBodyMaxBytes))
	var in siteBackupCreateBody
	if err := dec.Decode(&in); err != nil {
		if errors.Is(err, io.EOF) {
			return false, true
		}
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writePayloadTooLarge(w, rid, "request body exceeds the JSON endpoint limit")
		} else {
			writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid,
				"request body is not valid JSON", rid)
		}
		return false, false
	}
	return in.IncludeDB, true
}

// joinSiteBackupMessage keeps the root degradation note and the database note
// together; either may be empty.
func joinSiteBackupMessage(existing, addition string) string {
	switch {
	case existing == "":
		return addition
	case addition == "":
		return existing
	default:
		return existing + "; " + addition
	}
}

// siteBackupDBBundle prepares databases/ when include_db is set. It returns
// nil, true for an ordinary backup, so the caller keeps one code path.
func (s *APIServer) siteBackupDBBundle(w http.ResponseWriter, r *http.Request,
	rid, id string, includeDB bool) (*siteBackupDBBundle, bool) {
	if !includeDB {
		return nil, true
	}
	if s.dbrepo == nil {
		writeAPIError(w, http.StatusServiceUnavailable, codeDatabaseUnavailable,
			"the agent database registry is not configured on this node", rid)
		return nil, false
	}
	bundle, err := s.prepareSiteBackupDatabases(r.Context(), id)
	if err != nil {
		s.log.Error("agent api: site backup databases", "site", id, "err", err)
		writeAPIError(w, http.StatusInternalServerError, codeSiteBackupDBFailed,
			msgSiteBackupDBFailed, rid)
		return nil, false
	}
	return bundle, true
}

// prepareSiteBackupDatabases dumps each binding in id order and writes the
// manifest. A named error return lets the deferred cleanup cover every failure
// after the directory exists.
func (s *APIServer) prepareSiteBackupDatabases(ctx context.Context,
	siteID string) (bundle *siteBackupDBBundle, err error) {
	dir := filepath.Join(s.siteBackupWorkDir(),
		siteBackupDBDirPrefix+siteBackupDBSafeName(siteID))
	if err := os.RemoveAll(dir); err != nil {
		return nil, fmt.Errorf("site backup databases: clear scratch dir: %w", err)
	}
	if err := os.MkdirAll(dir, siteBackupDBDirMode); err != nil {
		return nil, fmt.Errorf("site backup databases: create scratch dir: %w", err)
	}
	defer func() {
		if err != nil {
			s.removeSiteBackupDBDir(dir)
		}
	}()
	bindings, err := s.siteDatabaseRepo().ListSiteDatabases(ctx, siteID)
	if err != nil {
		return nil, fmt.Errorf("site backup databases: %w", err)
	}
	dumper := newDatabaseDumper(s.dbrepo, s.agent.opts.Root)
	entries := make([]siteBackupDBEntry, 0, len(bindings))
	for _, binding := range bindings {
		entry, dumpErr := s.dumpSiteDatabase(ctx, dumper, dir, binding.DatabaseID)
		if dumpErr != nil {
			return nil, dumpErr
		}
		entries = append(entries, entry)
	}
	if err := writeSiteBackupDBManifest(dir, entries); err != nil {
		return nil, err
	}
	return &siteBackupDBBundle{
		source:   archive.Source{Path: dir, Name: siteBackupDBSourceName},
		included: len(entries) > 0,
		message:  siteBackupDBNoBindingsMessage(len(entries)),
		cleanup:  func() { s.removeSiteBackupDBDir(dir) },
	}, nil
}

// dumpSiteDatabase resolves one binding through the registry, runs the same
// planner and scope payload as P4d-5, and records the finished file's facts.
func (s *APIServer) dumpSiteDatabase(ctx context.Context, d *databaseDumper,
	dir, databaseID string) (siteBackupDBEntry, error) {
	db, err := s.dbrepo.GetDatabase(ctx, databaseID)
	if err != nil {
		return siteBackupDBEntry{}, fmt.Errorf("site backup database %s: %w", databaseID, err)
	}
	srv, err := s.dbrepo.GetServer(ctx, db.ServerID)
	if err != nil {
		return siteBackupDBEntry{}, fmt.Errorf("site backup database %s: %w", db.ID, err)
	}
	name := siteBackupDBSafeName(db.ID) + ".sql"
	archivePath := filepath.Join(dir, name)
	run, cleanup, err := d.engineRun(srv, db, archivePath)
	if err != nil {
		cleanup()
		return siteBackupDBEntry{}, fmt.Errorf("site backup database %s: %w", db.ID, err)
	}
	res := s.runSiteBackupDBDump(ctx, run)
	cleanup()
	if !res.OK {
		msg := res.Msg
		if msg == "" {
			msg = "database dump failed"
		}
		return siteBackupDBEntry{}, fmt.Errorf("site backup database %s: %s", db.ID, msg)
	}
	size, digest, err := databaseArchiveFacts(archivePath)
	if err != nil {
		return siteBackupDBEntry{}, fmt.Errorf("site backup database %s: %w", db.ID, err)
	}
	return siteBackupDBEntry{
		DatabaseID: db.ID, ServerID: srv.ID, Name: db.Name,
		Engine: string(srv.Engine), File: siteBackupDBSourceName + "/" + name,
		SizeBytes: size, SHA256: digest,
	}, nil
}

// runSiteBackupDBDump drains the child's frames while the scope runs, the same
// shape db_backup.go uses. Frames are discarded: a site backup has no job row
// to feed, and a dump line must not leak a connection detail into a log.
func (s *APIServer) runSiteBackupDBDump(ctx context.Context, run *protocol.DatabaseRun) protocol.JobResult {
	out := make(chan protocol.Frame, siteBackupDBFrameBuffer)
	done := rt.Go("agent.site.backup.database", func(context.Context) {
		for range out {
		}
	})
	res := siteBackupDBRun(s.agent, ctx, out, protocol.JobRun{
		ID: "job_" + randomID(), Kind: string(KindDatabaseDump), Database: run,
	})
	close(out)
	<-done
	return res
}

// writeSiteBackupDBManifest writes the empty-list form too, so include_db with
// no binding leaves a readable manifest rather than a bare directory.
func writeSiteBackupDBManifest(dir string, entries []siteBackupDBEntry) error {
	if entries == nil {
		entries = []siteBackupDBEntry{}
	}
	raw, err := json.MarshalIndent(siteBackupDBManifest{
		Format: siteBackupDBManifestFormat, Databases: entries,
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("site backup databases: encode manifest: %w", err)
	}
	raw = append(raw, '\n')
	path := filepath.Join(dir, siteBackupDBManifestName)
	if err := os.WriteFile(path, raw, siteBackupDBFileMode); err != nil {
		return fmt.Errorf("site backup databases: write manifest: %w", err)
	}
	return nil
}

// siteBackupDBSafeName turns an id into a file name. Allowed characters are
// kept; anything else becomes "_" and a short digest of the original id is
// appended, so two distinct ids cannot map to the same file.
func siteBackupDBSafeName(id string) string {
	raw := strings.TrimSpace(id)
	safe := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
			return r
		case r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			return r
		default:
			return '_'
		}
	}, raw)
	safe = strings.Trim(safe, ".")
	if safe == "" {
		safe = "database"
	}
	if safe != raw {
		sum := sha256.Sum256([]byte(raw))
		safe += "-" + hex.EncodeToString(sum[:4])
	}
	return safe
}

// siteBackupDBNoBindingsMessage explains the empty manifest without turning
// the backup into a failure.
func siteBackupDBNoBindingsMessage(count int) string {
	if count > 0 {
		return ""
	}
	return "the site has no bound databases; the backup contains no database dumps"
}

// removeSiteBackupDBDir is best effort: the caller is already answering or
// finishing the request, and a leftover scratch tree is logged rather than
// turned into a second error.
func (s *APIServer) removeSiteBackupDBDir(dir string) {
	if dir == "" {
		return
	}
	if err := os.RemoveAll(dir); err != nil {
		s.log.Warn("agent api: remove site database scratch dir", "dir", dir, "err", err)
	}
}
