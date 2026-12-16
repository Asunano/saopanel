package agentcore

// P3a: the HTTP handlers of the read-only site surface — the site list and one
// site, then the children (configuration versions, the certificate row, the
// backup catalogue and the trash shelf). The row mapping and routing live in
// api_sites.go; every handler here just gates, queries through s.db.SQL() and
// writes an envelope, so no SQL type needs importing (lint-arch rule 10).
//
// The parent gate is uniform: no agent database is 503 sites_unavailable, an
// unknown site is 404 site_not_found, and only then is a child read attempted.
// That keeps "the site is gone" (a typo or a stale panel cache) distinguishable
// from "this site has no backups yet", which an empty list would hide.

import (
	"net/http"
	"strconv"

	"saopanel/internal/paths"
	"saopanel/pkg/agentapi"
)

const (
	// siteVersionDefaultLimit and max are the §9.2 bounds: a history page shows
	// 100 entries, and 500 is the ceiling a client may ask for. Versions are
	// immutable, so there is no cursor to continue from — has_more only says
	// that the page was cut.
	siteVersionDefaultLimit = 100
	siteVersionMaxLimit     = 500
)

// The child SELECT lists. The scan order in the scanSite* functions must match
// them; everything except conf is shared by the list and the single-version
// read.
const (
	siteVersionColumns = `site_id, version, status, template, template_version,
		sha256, base_version, actor, tool, approval_id, note, created_at, committed_at`

	siteVersionConfColumns = `site_id, version, status, template, template_version,
		conf, sha256, base_version, actor, tool, approval_id, note, created_at, committed_at`

	siteCertificateColumns = `site_id, primary_domain, domains, status, not_before,
		not_after, serial, fingerprint_sha256, last_error, issued_at, renewed_at,
		updated_at`

	siteBackupColumns = `id, site_id, state, path, size_bytes, sha256,
		config_sha256, files_sha256, files_count, db_included, message, actor, tool,
		created_at, finished_at, deleted_at`

	siteTrashColumns = `id, site_id, site_json, conf, sha256, version, deleted_at,
		expires_at, restored_at, actor, tool, note`
)

// handleSiteList answers GET /v1/sites. The order is id ascending, not
// created_at: id is the stable key and the one a client can merge two agent
// snapshots by. P3a has no cursor, so the whole list is returned. The two
// layout directories travel with the list because a create form needs them
// before it has seen a site.
func (s *APIServer) handleSiteList(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.siteStoreReady(w, rid) {
		return
	}
	items, ok := siteScanAll(s, w, r, rid, "site list",
		`SELECT `+siteColumns+` FROM sp_sites ORDER BY id`, nil, scanSite)
	if !ok {
		return
	}
	webRoot, confDir := s.siteLayout()
	list := agentapi.SiteList{Items: items, WebRoot: webRoot, ConfDir: confDir}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: list, RequestID: rid})
}

// siteLayout is the node's site layout as SiteList reports it: where a site
// root is created and where the rendered site files live. The agent's
// SiteManager is the source (its constructor filled the defaults), with
// paths.WWW/paths.SiteConf as the fallback for a server built without one —
// NewSiteManager applies the same defaults, so the two cannot drift.
func (s *APIServer) siteLayout() (webRoot, confDir string) {
	webRoot, confDir = paths.WWW(), paths.SiteConf()
	if site := s.agent.site; site != nil {
		if site.opts.WebRoot != "" {
			webRoot = site.opts.WebRoot
		}
		if site.opts.ConfDir != "" {
			confDir = site.opts.ConfDir
		}
	}
	return webRoot, confDir
}

// handleSiteGet answers GET /v1/sites/{id}. An id that does not exist is 404
// site_not_found, never an empty Site; a hit carries the ETag header and a
// matching If-None-Match gets a bodyless 304.
func (s *APIServer) handleSiteGet(w http.ResponseWriter, r *http.Request, id, rid string) {
	if !s.siteStoreReady(w, rid) {
		return
	}
	site, found, ok := siteScanOne(s, w, r, rid, "site get",
		`SELECT `+siteColumns+` FROM sp_sites WHERE id = ?`, []any{id}, scanSite)
	if !ok {
		return
	}
	if !found {
		writeSiteNotFound(w, rid)
		return
	}
	writeSiteCached(w, r, rid, site.ETag, site)
}

// handleSiteVersions answers GET /v1/sites/{id}/versions?limit=. The order is
// version descending (newest first), the order a history table is read in.
// `current` is the parent site's configuration version, read in the same gate
// that proves the site exists, so the two answers cannot disagree.
func (s *APIServer) handleSiteVersions(w http.ResponseWriter, r *http.Request, id, rid string) {
	current, ok := s.siteParentVersion(w, r, id, rid)
	if !ok {
		return
	}
	limit := siteVersionLimit(r)
	items, ok := siteScanAll(s, w, r, rid, "site version list",
		`SELECT `+siteVersionColumns+` FROM sp_site_versions
		  WHERE site_id = ? ORDER BY version DESC LIMIT ?`, []any{id, limit + 1},
		func(sc siteScanner) (agentapi.SiteVersion, error) {
			return scanSiteVersion(sc, false)
		})
	if !ok {
		return
	}
	// Limit+1 is how the list answers has_more without a cursor: the extra row
	// proves there is more and is trimmed, never sent.
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	list := agentapi.SiteVersionList{Items: items, HasMore: hasMore, Current: current}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: list, RequestID: rid})
}

// handleSiteVersionGet answers GET /v1/sites/{id}/versions/{version}. A
// non-numeric or unknown version is a 404, not a 422: the difference tells a
// client nothing it can act on. The row is immutable, so its ETag never goes
// stale and a cached copy is always correct.
func (s *APIServer) handleSiteVersionGet(w http.ResponseWriter, r *http.Request, id, raw, rid string) {
	if !s.siteParentReady(w, r, id, rid) {
		return
	}
	version, err := strconv.Atoi(raw)
	if err != nil || version <= 0 {
		writeSiteVersionNotFound(w, rid)
		return
	}
	row, found, ok := siteScanOne(s, w, r, rid, "site version get",
		`SELECT `+siteVersionConfColumns+` FROM sp_site_versions
		  WHERE site_id = ? AND version = ?`, []any{id, version},
		func(sc siteScanner) (agentapi.SiteVersion, error) {
			return scanSiteVersion(sc, true)
		})
	if !ok {
		return
	}
	if !found {
		writeSiteVersionNotFound(w, rid)
		return
	}
	writeSiteCached(w, r, rid, row.ETag, row)
}

// handleSiteCertificate answers GET /v1/sites/{id}/certificates. One site has
// at most one live certificate (site_id is the primary key), so this is a
// single-resource read, not a list; a site that never had one is 404
// certificate_not_found rather than a synthetic empty object.
func (s *APIServer) handleSiteCertificate(w http.ResponseWriter, r *http.Request, id, rid string) {
	if !s.siteParentReady(w, r, id, rid) {
		return
	}
	cert, found, ok := siteScanOne(s, w, r, rid, "site certificate",
		`SELECT `+siteCertificateColumns+` FROM sp_site_certificates WHERE site_id = ?`,
		[]any{id}, scanSiteCertificate)
	if !ok {
		return
	}
	if !found {
		writeAPIError(w, http.StatusNotFound, "certificate_not_found",
			"this site has no certificate record", rid)
		return
	}
	writeSiteCached(w, r, rid, cert.ETag, cert)
}

// handleSiteBackups answers GET /v1/sites/{id}/backups. The order is created_at
// descending: the backup a caller wants is almost always the newest one, and
// created_at is the index the sweeper already relies on. Soft-deleted rows stay
// listed with deleted_at set — the row is the only proof the archive existed.
func (s *APIServer) handleSiteBackups(w http.ResponseWriter, r *http.Request, id, rid string) {
	if !s.siteParentReady(w, r, id, rid) {
		return
	}
	items, ok := siteScanAll(s, w, r, rid, "site backup list",
		`SELECT `+siteBackupColumns+` FROM sp_site_backups
		  WHERE site_id = ? ORDER BY created_at DESC, id DESC`, []any{id}, scanSiteBackup)
	if !ok {
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: agentapi.SiteBackupList{Items: items}, RequestID: rid,
	})
}

// handleSiteBackupGet answers GET /v1/sites/{id}/backups/{backup_id}. The
// lookup is scoped by site_id as well as id: a backup id from another site is a
// 404, not a cross-site read.
func (s *APIServer) handleSiteBackupGet(w http.ResponseWriter, r *http.Request, id, backupID, rid string) {
	if !s.siteParentReady(w, r, id, rid) {
		return
	}
	backup, found, ok := siteScanOne(s, w, r, rid, "site backup get",
		`SELECT `+siteBackupColumns+` FROM sp_site_backups
		  WHERE id = ? AND site_id = ?`, []any{backupID, id}, scanSiteBackup)
	if !ok {
		return
	}
	if !found {
		writeAPIError(w, http.StatusNotFound, "backup_not_found",
			"no backup with that id exists for this site", rid)
		return
	}
	writeSiteCached(w, r, rid, backup.ETag, backup)
}

// handleSiteTrashList answers GET /v1/sites/trash. There is no parent gate: the
// site row is gone by definition, and the trash row is the record. Rows are
// newest-deleted first, and a restored row stays listed with restored_at set
// until the sweeper removes it.
func (s *APIServer) handleSiteTrashList(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.siteStoreReady(w, rid) {
		return
	}
	items, ok := siteScanAll(s, w, r, rid, "site trash list",
		`SELECT `+siteTrashColumns+` FROM sp_site_trash
		  ORDER BY deleted_at DESC, id DESC`, nil, scanSiteTrash)
	if !ok {
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: agentapi.SiteTrashList{Items: items}, RequestID: rid,
	})
}

// siteParentReady is the 503/404 gate every child read shares. It reports false
// when a response has already been written, so a handler only has to return.
func (s *APIServer) siteParentReady(w http.ResponseWriter, r *http.Request, id, rid string) bool {
	if !s.siteStoreReady(w, rid) {
		return false
	}
	exists, err := s.siteExists(r, id)
	if err != nil {
		s.writeSiteStoreError(w, rid, "site lookup", err)
		return false
	}
	if !exists {
		writeSiteNotFound(w, rid)
		return false
	}
	return true
}

// siteParentVersion is the version list's parent gate: 503/404 exactly like
// siteParentReady, plus the site's configuration version, reported as current.
func (s *APIServer) siteParentVersion(w http.ResponseWriter, r *http.Request, id, rid string) (int, bool) {
	if !s.siteStoreReady(w, rid) {
		return 0, false
	}
	current, found, err := s.siteCurrentVersion(r, id)
	if err != nil {
		s.writeSiteStoreError(w, rid, "site lookup", err)
		return 0, false
	}
	if !found {
		writeSiteNotFound(w, rid)
		return 0, false
	}
	return current, true
}

// siteExists is the parent lookup. It uses Query/Next rather than QueryRow so
// the "not found" answer needs no database/sql sentinel in this package
// (lint-arch rule 10): no row is simply false, and a real error stays an error.
func (s *APIServer) siteExists(r *http.Request, id string) (bool, error) {
	_, found, err := s.siteCurrentVersion(r, id)
	return found, err
}

// siteCurrentVersion reads the site's configuration version (sp_sites.version,
// as Site.ConfigVersion). Both parent gates share it: existence needs only the
// row, and the version list needs no second query.
func (s *APIServer) siteCurrentVersion(r *http.Request, id string) (int, bool, error) {
	rows, err := s.db.SQL().QueryContext(r.Context(), `SELECT version FROM sp_sites WHERE id = ?`, id)
	if err != nil {
		return 0, false, err
	}
	defer rows.Close()
	if rows.Next() {
		var version int
		if err := rows.Scan(&version); err != nil {
			return 0, false, err
		}
		return version, true, nil
	}
	if err := rows.Err(); err != nil {
		return 0, false, err
	}
	return 0, false, nil
}

func writeSiteNotFound(w http.ResponseWriter, rid string) {
	writeAPIError(w, http.StatusNotFound, "site_not_found",
		"no site with that id exists on this node", rid)
}

func writeSiteVersionNotFound(w http.ResponseWriter, rid string) {
	writeAPIError(w, http.StatusNotFound, "version_not_found",
		"no such configuration version exists for this site", rid)
}

// writeSiteCached writes one single-resource read with its validator: the ETag
// header always, a bodyless 304 on a match, else the envelope. Every
// single-resource read ends here, so the If-None-Match rule cannot drift.
func writeSiteCached(w http.ResponseWriter, r *http.Request, rid, etag string, data any) {
	w.Header().Set("ETag", etag)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: data, RequestID: rid})
}

// siteVersionLimit parses ?limit= with the §9.2 default and ceiling. A value
// that is not a positive integer keeps the default instead of failing: an
// unparseable limit is a client bug, not a reason to refuse a read.
func siteVersionLimit(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || n <= 0 {
		return siteVersionDefaultLimit
	}
	if n > siteVersionMaxLimit {
		return siteVersionMaxLimit
	}
	return n
}

// siteScanAll runs one read query and maps every row. It reports false when a
// response was already written (a store error), which is why the list handlers
// differ only in SQL and DTO.
func siteScanAll[T any](s *APIServer, w http.ResponseWriter, r *http.Request, rid, what, query string, args []any, scan func(siteScanner) (T, error)) ([]T, bool) {
	rows, err := s.db.SQL().QueryContext(r.Context(), query, args...)
	if err != nil {
		s.writeSiteStoreError(w, rid, what+" query", err)
		return nil, false
	}
	defer rows.Close()

	items := make([]T, 0, 8)
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			s.writeSiteStoreError(w, rid, what+" scan", err)
			return nil, false
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		s.writeSiteStoreError(w, rid, what+" rows", err)
		return nil, false
	}
	return items, true
}

// siteScanOne reads at most one row. found separates "no row" from a store
// error; ok is false only when a response has already been written.
func siteScanOne[T any](s *APIServer, w http.ResponseWriter, r *http.Request, rid, what, query string, args []any, scan func(siteScanner) (T, error)) (item T, found, ok bool) {
	var zero T
	rows, err := s.db.SQL().QueryContext(r.Context(), query, args...)
	if err != nil {
		s.writeSiteStoreError(w, rid, what+" query", err)
		return zero, false, false
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			s.writeSiteStoreError(w, rid, what+" rows", err)
			return zero, false, false
		}
		return zero, false, true
	}
	item, err = scan(rows)
	if err != nil {
		s.writeSiteStoreError(w, rid, what+" scan", err)
		return zero, false, false
	}
	return item, true, true
}
