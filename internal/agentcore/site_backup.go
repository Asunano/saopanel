package agentcore

// P3c: POST /v1/sites/{id}/backups — one synchronous tar.gz of the current
// configuration and the site root, recorded in sp_site_backups and answerable
// with a ready row.
//
// The design (agent-api §3.6, plan 15 §3.6) describes an asynchronous job: a
// creating row, 202, a detached worker. This round is deliberately synchronous:
// the archive is built inside the request and the row is inserted ready, so a
// caller that gets 201 knows the bytes exist and hashes match. The cost is a
// request that lasts as long as tar does; restore/clone and the detached
// retention sweeper are later rounds.
//
// Bundle layout:
//
//	site.conf      the rendered configuration file that is on disk now
//	root/          the site root, when it exists and is a directory
//
// The configuration always comes from the SiteManager's ConfDir (the file nginx
// includes), never from a request path; the copied row's conf column comes from
// the current version (repo.GetVersion), so the row and the archive describe the
// same configuration version even if the file changed after the read.
//
// Order: archive first, row second. A failed row insert removes the archive
// again; a failed archive never leaves a row. The temporary file lives under
// state/work and is renamed into state/backups/<site>/ (both under the agent
// root, so the rename is same-filesystem).

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"saopanel/internal/archive"
	"saopanel/internal/core/siterepo"
	"saopanel/internal/paths"
	"saopanel/internal/site"
	"saopanel/pkg/agentapi"
)

const (
	siteBackupIDPrefix = "bak_"
	// The two archive roots. They are the names a restore and a clone look
	// for, so they are constants rather than derived base names.
	siteBackupConfName = "site.conf"
	siteBackupRootName = "root"
	siteBackupFileMode = 0o600
	siteBackupDirMode  = 0o700
)

// siteBackupArchive is the finished file, before it has a row.
type siteBackupArchive struct {
	ID         string
	Path       string
	SizeBytes  int64
	SHA256     string
	FilesCount int64
	// DBIncluded is true when databases/ carries at least one dump. The flag
	// is about content, not intent: include_db with no binding leaves it false
	// and only the empty manifest records that the site was asked with it.
	DBIncluded bool
	Message    string
}

// siteBackupCreateResult is the POST answer's data. The row travels under
// "backup" so the panel's existing backup catalogue view keeps its shape.
type siteBackupCreateResult struct {
	Backup agentapi.SiteBackup `json:"backup"`
}

// handleSiteBackupCreate answers POST /v1/sites/{id}/backups. The per-site lock
// is the update's: a backup read of the configuration and root must not
// interleave with a write that replaces either while tar walks it.
func (s *APIServer) handleSiteBackupCreate(w http.ResponseWriter, r *http.Request,
	id, rid string) {
	unlock := lockSiteUpdate(id)
	defer unlock()
	repo := siterepo.New(s.db.SQL(), s.agent.NodeID(), s.now)
	current, version, ok := s.readSiteBackupTarget(w, r, rid, repo, id)
	if !ok {
		return
	}
	includeDB, ok := decodeSiteBackupCreateBody(w, r, rid)
	if !ok {
		return
	}
	built, ok := s.buildSiteBackup(w, r, rid, id, current, includeDB)
	if !ok {
		return
	}
	out, ok := s.recordSiteBackup(w, r, rid, repo, current, version, built)
	if !ok {
		return
	}
	// Retention runs after the ready row exists, so the new backup always
	// counts against keep. A prune failure is logged and nothing more: the
	// archive the caller just asked for is already on disk and recorded, and
	// turning a housekeeping error into a 500 would report a failed backup
	// that is in fact complete.
	if pruned, err := s.pruneSiteBackups(r.Context(), repo, id, siteBackupKeep); err != nil {
		s.log.Warn("agent api: site backup prune after create",
			"site", id, "pruned", pruned, "err", err)
	}
	w.Header().Set("Location", siteBackupLocation(id, out.ID))
	w.Header().Set("ETag", out.ETag)
	writeAPIJSON(w, http.StatusCreated, agentapi.Envelope{
		OK: true, Data: siteBackupCreateResult{Backup: out}, RequestID: rid,
	})
}

// readSiteBackupTarget reads the parent row and the configuration version it
// names. A missing site is 404; a row whose current version is absent is a
// broken store (500), because a backup of bytes nobody can identify is not a
// backup of the site.
func (s *APIServer) readSiteBackupTarget(w http.ResponseWriter, r *http.Request,
	rid string, repo *siterepo.Repo, id string) (siterepo.Site, siterepo.Version, bool) {
	current, err := repo.GetSite(r.Context(), id)
	if err != nil {
		if errors.Is(err, siterepo.ErrNotFound) {
			writeSiteNotFound(w, rid)
		} else {
			s.writeSiteStoreError(w, rid, "site backup lookup", err)
		}
		return siterepo.Site{}, siterepo.Version{}, false
	}
	version, err := repo.GetVersion(r.Context(), id, current.Version)
	if err != nil {
		s.log.Error("agent api: site backup read configuration",
			"id", id, "version", current.Version, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"the site's current configuration version cannot be read", rid)
		return siterepo.Site{}, siterepo.Version{}, false
	}
	return current, version, true
}

// buildSiteBackup resolves the sources and writes the archive. The
// configuration file is mandatory: the row may name a version, but the bundle
// is only useful if it contains the file nginx actually includes. When
// include_db is set, the database dumps are made before tar runs, so a dump
// failure still refuses the whole backup instead of recording a file-only row
// the caller did not ask for.
func (s *APIServer) buildSiteBackup(w http.ResponseWriter, r *http.Request,
	rid, id string, current siterepo.Site, includeDB bool) (siteBackupArchive, bool) {
	confPath := filepath.Join(s.agent.site.opts.ConfDir, site.ConfigFileName(id))
	if !siteBackupConfReady(w, rid, confPath) {
		return siteBackupArchive{}, false
	}
	sources, message, err := siteBackupSources(current, confPath)
	if err != nil {
		s.log.Error("agent api: site backup sources", "id", id, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot read the site root for the backup", rid)
		return siteBackupArchive{}, false
	}
	bundle, ok := s.siteBackupDBBundle(w, r, rid, id, includeDB)
	if !ok {
		return siteBackupArchive{}, false
	}
	if bundle != nil {
		defer bundle.cleanup()
		sources = append(sources, bundle.source)
		message = joinSiteBackupMessage(message, bundle.message)
	}
	built, err := writeSiteBackupArchive(r.Context(), s.siteBackupWorkDir(),
		s.siteBackupDir(id), sources)
	if err != nil {
		s.log.Error("agent api: site backup archive", "id", id, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot build the site backup archive", rid)
		return siteBackupArchive{}, false
	}
	if bundle != nil {
		built.DBIncluded = bundle.included
	}
	built.Message = message
	return built, true
}

// siteBackupConfReady proves the file is a regular file. A missing or
// unreadable file is a store/agent inconsistency, not a client error.
func siteBackupConfReady(w http.ResponseWriter, rid, path string) bool {
	info, err := os.Stat(path)
	if err == nil && info.Mode().IsRegular() {
		return true
	}
	reason := "is not a regular file"
	if errors.Is(err, fs.ErrNotExist) {
		reason = "is missing"
	} else if err != nil {
		reason = "cannot be read"
	}
	writeAPIError(w, http.StatusInternalServerError, "internal",
		"the site configuration file "+reason, rid)
	return false
}

// siteBackupSources builds the archive sources. The root is optional: a site
// whose root was never created (or was removed by the operator) still gets its
// configuration archived, and message says the bundle is configuration-only so
// the caller is not misled by a ready row.
func siteBackupSources(current siterepo.Site, confPath string) ([]archive.Source, string, error) {
	sources := []archive.Source{{Path: confPath, Name: siteBackupConfName}}
	switch info, err := os.Stat(current.Root); {
	case current.Root == "":
		return sources, "the site has no root; the backup contains the configuration only", nil
	case err == nil && info.IsDir():
		return append(sources, archive.Source{Path: current.Root, Name: siteBackupRootName}), "", nil
	case err == nil:
		return sources, fmt.Sprintf(
			"site root %s is not a directory; the backup contains the configuration only",
			current.Root), nil
	case errors.Is(err, fs.ErrNotExist):
		return sources, fmt.Sprintf(
			"site root %s is missing; the backup contains the configuration only",
			current.Root), nil
	default:
		return nil, "", fmt.Errorf("stat site root %s: %w", current.Root, err)
	}
}

// writeSiteBackupArchive compresses into state/work, hashes the finished bytes
// and moves them into the per-site catalogue directory.
func writeSiteBackupArchive(ctx context.Context, workDir, finalDir string,
	sources []archive.Source) (siteBackupArchive, error) {
	if err := os.MkdirAll(finalDir, siteBackupDirMode); err != nil {
		return siteBackupArchive{}, err
	}
	// MkdirAll keeps the mode of an existing directory; the catalogue is
	// 0700 whether it was created now or by an older build.
	if err := os.Chmod(finalDir, siteBackupDirMode); err != nil {
		return siteBackupArchive{}, err
	}
	tmp, cleanup, err := archive.TempFile(workDir)
	if err != nil {
		return siteBackupArchive{}, err
	}
	defer cleanup()
	defer tmp.Close()
	stats, err := archive.Compress(ctx, tmp, archive.FormatTarGz, sources)
	if err != nil {
		return siteBackupArchive{}, err
	}
	if err := tmp.Sync(); err != nil {
		return siteBackupArchive{}, err
	}
	info, err := tmp.Stat()
	if err != nil {
		return siteBackupArchive{}, err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return siteBackupArchive{}, err
	}
	digest := sha256.New()
	if _, err := io.Copy(digest, tmp); err != nil {
		return siteBackupArchive{}, err
	}
	id := siteBackupIDPrefix + randomID()
	final := filepath.Join(finalDir, id+".tar.gz")
	if err := placeSiteBackup(tmp, final, info.Size()); err != nil {
		_ = os.Remove(final)
		return siteBackupArchive{}, err
	}
	return siteBackupArchive{
		ID: id, Path: final, SizeBytes: info.Size(),
		SHA256:     hex.EncodeToString(digest.Sum(nil)),
		FilesCount: int64(stats.Files),
	}, nil
}

// placeSiteBackup moves the finished archive. The rename is the normal path
// (state/work and state/backups share the agent root); the copy is the fallback
// for a root split across filesystems. The final name is unique, so O_EXCL is
// an invariant check, not a race guard.
func placeSiteBackup(tmp *os.File, final string, size int64) error {
	if err := os.Rename(tmp.Name(), final); err == nil {
		return nil
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	dst, err := os.OpenFile(final, os.O_WRONLY|os.O_CREATE|os.O_EXCL, siteBackupFileMode)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(dst, tmp)
	if copyErr == nil {
		copyErr = dst.Sync()
	}
	closeErr := dst.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if n != size {
		return fmt.Errorf("copied %d bytes into %s, want %d", n, final, size)
	}
	return nil
}

// recordSiteBackup inserts the ready row. A row that cannot be written removes
// the archive again: an unlisted file under state/backups would be invisible to
// every catalogue read and to the retention sweeper.
func (s *APIServer) recordSiteBackup(w http.ResponseWriter, r *http.Request, rid string,
	repo *siterepo.Repo, current siterepo.Site, version siterepo.Version,
	built siteBackupArchive) (agentapi.SiteBackup, bool) {
	snapshot, err := json.Marshal(siteWireFromRepo(current))
	if err != nil {
		s.removeSiteBackupArchive(built.Path, "site snapshot")
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot encode the site row for the backup", rid)
		return agentapi.SiteBackup{}, false
	}
	now := time.UnixMilli(s.now().UTC().UnixMilli()).UTC()
	row := siterepo.Backup{
		ID: built.ID, SiteID: current.ID, State: siterepo.BackupReady,
		Path: built.Path, SiteJSON: string(snapshot), Conf: version.Conf,
		SizeBytes: built.SizeBytes, SHA256: built.SHA256,
		ConfigSHA256: site.SHA256Hex(version.Conf), FilesCount: built.FilesCount,
		DBIncluded: built.DBIncluded, Message: built.Message,
		Actor: apiLocalAdminActor, Tool: apiToolSitesBackup,
		ApprovalID: s.siteCreateApprovalID(r),
		CreatedAt:  now, FinishedAt: &now,
	}
	if err := repo.InsertBackup(r.Context(), row); err != nil {
		s.log.Error("agent api: insert site backup", "id", built.ID, "err", err)
		s.removeSiteBackupArchive(built.Path, "row insert")
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot record the backup in the agent database", rid)
		return agentapi.SiteBackup{}, false
	}
	return siteBackupWire(row), true
}

// removeSiteBackupArchive is best effort: the caller is already answering the
// real failure, and a leftover file is logged rather than turned into a second
// error the client cannot act on.
func (s *APIServer) removeSiteBackupArchive(path, what string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.log.Error("agent api: remove backup after "+what, "path", path, "err", err)
	}
}

// siteBackupWire maps the inserted row back to the read surface's shape. The
// ETag uses created_at as UnixMilli, exactly like scanSiteBackup.
func siteBackupWire(row siterepo.Backup) agentapi.SiteBackup {
	return agentapi.SiteBackup{
		ID: row.ID, SiteID: row.SiteID, State: row.State, Path: row.Path,
		SizeBytes: row.SizeBytes, SHA256: row.SHA256,
		ConfigSHA256: row.ConfigSHA256, FilesSHA256: row.FilesSHA256,
		FilesCount: int(row.FilesCount), DBIncluded: row.DBIncluded,
		Message: row.Message, Actor: row.Actor, Tool: row.Tool,
		CreatedAt: row.CreatedAt.UTC(), FinishedAt: row.FinishedAt,
		ETag: siteBackupETag(row.ID, row.State, row.CreatedAt.UnixMilli()),
	}
}

// siteBackupLocation is the read path of the row just created.
func siteBackupLocation(siteID, backupID string) string {
	return apiPathSites + "/" + siteID + "/" + siteRouteBackups + "/" + backupID
}

// siteBackupWorkDir is the panel-owned scratch tree, the same one the file
// archive endpoints use.
func (s *APIServer) siteBackupWorkDir() string {
	return paths.Under(s.agent.opts.Root).Work()
}

// siteBackupDir is the per-site catalogue directory under state/backups.
func (s *APIServer) siteBackupDir(id string) string {
	return filepath.Join(paths.Under(s.agent.opts.Root).Backups(), id)
}
