package agentcore

// P3a: the site read surface's routing and its row mapping. GET /v1/sites and
// its children read the agent's own sp_sites, sp_site_versions,
// sp_site_certificates, sp_site_backups and sp_site_trash tables
// (migrations/node/0002_sites.sql, 0004_site_certificates_backups.sql) and
// nothing else: no filesystem walk, no archive open, no nginx probe, no panel
// DB. The HTTP handlers live in api_sites_read.go; the scans and validators
// stay here. database/sql is deliberately absent (lint-arch rule 10 keeps
// transport and SQL apart): the handle comes from s.db.SQL(), exactly like
// api_logs_audit.go. A broken domains JSON degrades to an empty array instead
// of failing the request: one unreadable row must not hide the others.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"saopanel/pkg/agentapi"
)

const (
	apiPathSites      = "/v1/sites"
	apiPathSitesTrash = apiPathSites + "/trash"

	// The route words under /v1/sites/{id}/. They are constants because the
	// dispatcher and the handlers must agree on the exact spelling.
	siteRouteVersions     = "versions"
	siteRouteCertificates = "certificates"
	siteRouteBackups      = "backups"
	// siteRouteDatabases is the P4d-6 binding collection: GET lists, POST binds,
	// and DELETE /{database_id} unbinds.
	siteRouteDatabases = "databases"
	// siteRouteRestore is the action word of
	// POST /v1/sites/{id}/versions/{version}/restore (P3b-5).
	siteRouteRestore = "restore"
	siteRouteClone   = "clone" // POST .../{backup_id}/clone creates a new site (P3c)
	// siteRouteProbe is the action word of POST /v1/sites/{id}/probe (P3d-3):
	// read semantics under a write method, because it makes a local HTTP
	// request instead of reading a row (agent-api §9.2).
	siteRouteProbe = "probe"
)

// siteColumns is the SELECT list of one sp_sites row. The scan order in
// scanSite must match it; the DB `version` is the config version and
// `resource_version` the concurrency one, which the response calls version
// (agent-api §7.6).
const siteColumns = `id, name, domains, root, runtime, listen_port,
	version, resource_version, template, template_version, tls, force_https, hsts,
	php_version, upstream, category, created_at, updated_at`

// routeSites dispatches the site surface. It reports false for every other
// path so the caller can keep answering its own JSON 404. It runs before the
// file/log dispatcher because both start at /v1.
//
// Every path under /v1/sites/ is claimed here, including a malformed one: a
// deep path is this surface's 404, not a fall-through to the file routes that
// would read the first segment as a filesystem path.
func (s *APIServer) routeSites(w http.ResponseWriter, r *http.Request, rid string) bool {
	if r.URL.Path == apiPathSites {
		// GET is the P3a list; POST is the P3b-3 create. The method split
		// lives in api_sites_write.go so this dispatcher stays read-shaped.
		s.routeSiteCollection(w, r, rid)
		return true
	}
	segs, ok := sitePathSegments(r.URL.Path)
	if !ok {
		return false
	}
	// /v1/sites/trash is the collection, matched before {id}.
	if r.URL.Path == apiPathSitesTrash {
		if requireGET(w, r, rid) {
			s.handleSiteTrashList(w, r, rid)
		}
		return true
	}
	if !validSiteSegments(segs) {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
		return true
	}
	// /v1/sites/trash/{trash_id}/restore is matched before the purge: its POST
	// must never be read as a site id or as a child of a site named "trash".
	if len(segs) == 3 && segs[0] == siteTrashSegment && segs[2] == siteRouteRestore {
		s.routeSiteTrashRestore(w, r, segs[1], rid)
		return true
	}
	// /v1/sites/trash/{trash_id} is a trash entry, not a site's child: it is
	// matched before the {id} shapes so the purge is never read as a site id.
	if len(segs) == 2 && segs[0] == siteTrashSegment {
		s.routeSiteTrashItem(w, r, segs[1], rid)
		return true
	}
	// /v1/sites/preview is the collection's render-only POST, not a site id.
	if len(segs) == 1 && segs[0] == siteRoutePreview {
		s.routeSitePreview(w, r, rid)
		return true
	}
	if len(segs) == 1 {
		// GET is the P3a read; PUT is the P3b-4 full replace and DELETE the
		// P3b-6 archive. The method split lives in api_sites_write.go so this
		// dispatcher stays read-shaped.
		s.routeSiteItem(w, r, segs[0], rid)
		return true
	}
	s.routeSiteChild(w, r, rid, segs)
	return true
}

// routeSiteChild dispatches the shapes /v1/sites/{id}/{kind}[/{key}] and the
// one action route /v1/sites/{id}/versions/{version}/restore. An unknown kind
// or a deeper path is a 404, and the 405 for a write method is decided per
// endpoint so only a route that exists can answer it.
func (s *APIServer) routeSiteChild(w http.ResponseWriter, r *http.Request, rid string, segs []string) {
	id, kind := segs[0], segs[1]
	switch {
	case len(segs) == 2 && kind == siteRouteVersions:
		if requireGET(w, r, rid) {
			s.handleSiteVersions(w, r, id, rid)
		}
	case len(segs) >= 2 && kind == siteRouteCertificates:
		// The method split lives in api_sites_write.go (P3c's issue/delete/settings).
		s.routeSiteCertificatePath(w, r, id, segs[2:], rid)
	case len(segs) == 2 && kind == siteRouteBackups:
		s.routeSiteBackups(w, r, id, rid)
	case len(segs) == 2 && kind == siteRouteDatabases:
		s.routeSiteDatabases(w, r, id, rid)
	case len(segs) == 3 && kind == siteRouteDatabases:
		s.routeSiteDatabaseItem(w, r, id, segs[2], rid)
	// The probe is a POST with read semantics, routed outside runWrite.
	case len(segs) == 2 && kind == siteRouteProbe:
		s.routeSiteProbe(w, r, id, rid)
	// The restore action is matched before the three-segment version read: the
	// longer path is its own route, and its POST must never be read as a
	// version number.
	case len(segs) == 4 && kind == siteRouteVersions && segs[3] == siteRouteRestore:
		s.routeSiteVersionRestore(w, r, id, segs[2], rid)
	case len(segs) == 3 && kind == siteRouteVersions:
		if requireGET(w, r, rid) {
			s.handleSiteVersionGet(w, r, id, segs[2], rid)
		}
	case len(segs) >= 3 && kind == siteRouteBackups:
		// Item read/delete, the restore and clone actions; the split lives in
		// api_sites_write.go so this dispatcher stays read-shaped.
		s.routeSiteBackupPath(w, r, id, segs[2:], rid)
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	}
}

// sitePathSegments splits what follows /v1/sites/. The second result is false
// only for a path outside the surface, so the caller can still hand an
// unrelated /v1 path to the next dispatcher.
func sitePathSegments(p string) ([]string, bool) {
	rest, ok := strings.CutPrefix(p, apiPathSites+"/")
	if !ok {
		return nil, false
	}
	if rest == "" {
		// A trailing slash names no site; an empty segment fails validation.
		return []string{""}, true
	}
	return strings.Split(rest, "/"), true
}

// validSiteSegments rejects the shapes no handler should see. A segment is
// non-empty and not a dot entry, and a path has at most id/kind/key/action:
// anything else is a 404 instead of being coerced into a site id that contains
// a slash. The fourth segment exists for the version restore action.
func validSiteSegments(segs []string) bool {
	if len(segs) == 0 || len(segs) > 4 {
		return false
	}
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// siteStoreReady is the fail-closed gate: a server built without the agent
// database has no sites, and an empty list would look like "this node has no
// sites" rather than "the store is missing".
func (s *APIServer) siteStoreReady(w http.ResponseWriter, rid string) bool {
	if s.db != nil {
		return true
	}
	writeAPIError(w, http.StatusServiceUnavailable, "sites_unavailable",
		"the agent site store is not configured", rid)
	return false
}

// writeSiteStoreError keeps the SQL error in the agent log. The message may
// name the database file, so the client gets a stable code instead.
func (s *APIServer) writeSiteStoreError(w http.ResponseWriter, rid, what string, err error) {
	s.log.Error("agent api: "+what+" failed", "err", err)
	writeAPIError(w, http.StatusInternalServerError, "internal",
		"cannot read the site store", rid)
}

// siteScanner is the Scan half shared by *sql.Rows and *sql.Row, declared as an
// interface so the row mapping stays testable and one function serves both
// endpoints.
type siteScanner interface {
	Scan(dest ...any) error
}

// scanSite maps one sp_sites row to the wire type. The DB `version` column
// becomes config_version, `resource_version` becomes version (and the etag
// number), and `listen_port` is exposed as `listen`; a broken domains JSON
// becomes an empty array (§9.3 read relaxation).
func scanSite(sc siteScanner) (agentapi.Site, error) {
	var (
		site                      agentapi.Site
		domains                   string
		tls, forceHTTPS, hsts     int
		createdAt, updatedAtMilli int64
	)
	err := sc.Scan(&site.ID, &site.Name, &domains, &site.Root, &site.Runtime,
		&site.Listen, &site.ConfigVersion, &site.Version,
		&site.Template, &site.TemplateVersion, &tls, &forceHTTPS, &hsts,
		&site.PHPVersion, &site.Upstream, &site.Category,
		&createdAt, &updatedAtMilli)
	if err != nil {
		return agentapi.Site{}, err
	}
	site.Domains = decodeSiteDomains(domains)
	site.TLS = tls != 0
	site.ForceHTTPS = forceHTTPS != 0
	site.HSTS = hsts != 0
	site.ETag = siteETag(site.ID, site.Version)
	site.CreatedAt = time.UnixMilli(createdAt).UTC()
	site.UpdatedAt = time.UnixMilli(updatedAtMilli).UTC()
	return site, nil
}

// scanSiteVersion maps one sp_site_versions row. The dest slice is built in
// column order so the list and the single-version read share one Scan: withConf
// is the only difference and it is the field the list must not return.
func scanSiteVersion(sc siteScanner, withConf bool) (agentapi.SiteVersion, error) {
	var (
		version   agentapi.SiteVersion
		conf      string
		approval  *string
		note      *string
		createdAt int64
		committed *int64
	)
	dest := []any{&version.SiteID, &version.Version, &version.Status,
		&version.Template, &version.TemplateVersion}
	if withConf {
		dest = append(dest, &conf)
	}
	dest = append(dest, &version.SHA256, &version.BaseVersion, &version.Actor,
		&version.Tool, &approval, &note, &createdAt, &committed)
	if err := sc.Scan(dest...); err != nil {
		return agentapi.SiteVersion{}, err
	}
	version.Conf = conf
	version.ApprovalID = textOrEmpty(approval)
	version.Note = textOrEmpty(note)
	version.CreatedAt = time.UnixMilli(createdAt).UTC()
	version.CommittedAt = timeOrNil(committed)
	version.ETag = siteVersionETag(version.SiteID, version.Version)
	return version, nil
}

// scanSiteCertificate maps the one sp_site_certificates row. A broken domains
// JSON degrades to an empty array like the site list does.
func scanSiteCertificate(sc siteScanner) (agentapi.SiteCertificate, error) {
	var (
		cert                                 agentapi.SiteCertificate
		domains                              string
		notBefore, notAfter, issued, renewed *int64
		serial, fingerprint, lastError       *string
		updatedAt                            int64
	)
	if err := sc.Scan(&cert.SiteID, &cert.PrimaryDomain, &domains, &cert.Status,
		&notBefore, &notAfter, &serial, &fingerprint, &lastError,
		&issued, &renewed, &updatedAt); err != nil {
		return agentapi.SiteCertificate{}, err
	}
	cert.Domains = decodeSiteDomains(domains)
	cert.NotBefore = timeOrNil(notBefore)
	cert.NotAfter = timeOrNil(notAfter)
	cert.Serial = textOrEmpty(serial)
	cert.FingerprintSHA256 = textOrEmpty(fingerprint)
	cert.LastError = textOrEmpty(lastError)
	cert.IssuedAt = timeOrNil(issued)
	cert.RenewedAt = timeOrNil(renewed)
	cert.UpdatedAt = time.UnixMilli(updatedAt).UTC()
	cert.ETag = siteCertificateETag(cert.SiteID, updatedAt)
	return cert, nil
}

// scanSiteBackup maps one sp_site_backups row. db_included is stored as 0/1
// because SQLite has no boolean type; the wire type is a bool.
func scanSiteBackup(sc siteScanner) (agentapi.SiteBackup, error) {
	var (
		backup    agentapi.SiteBackup
		createdAt int64
		finished  *int64
		deleted   *int64
		dbBytes   int
	)
	if err := sc.Scan(&backup.ID, &backup.SiteID, &backup.State, &backup.Path,
		&backup.SizeBytes, &backup.SHA256, &backup.ConfigSHA256, &backup.FilesSHA256,
		&backup.FilesCount, &dbBytes, &backup.Message, &backup.Actor, &backup.Tool,
		&createdAt, &finished, &deleted); err != nil {
		return agentapi.SiteBackup{}, err
	}
	backup.DBIncluded = dbBytes != 0
	backup.CreatedAt = time.UnixMilli(createdAt).UTC()
	backup.FinishedAt = timeOrNil(finished)
	backup.DeletedAt = timeOrNil(deleted)
	backup.ETag = siteBackupETag(backup.ID, backup.State, createdAt)
	return backup, nil
}

// scanSiteTrash maps one sp_site_trash row. site_json and conf stay the stored
// TEXT, and the ETag uses the config version captured at delete time, which is
// the number a restore precondition compares (§3.1.3).
func scanSiteTrash(sc siteScanner) (agentapi.SiteTrash, error) {
	var (
		entry     agentapi.SiteTrash
		deletedAt int64
		expiresAt int64
		restored  *int64
		actor     *string
		tool      *string
		note      *string
	)
	if err := sc.Scan(&entry.ID, &entry.SiteID, &entry.SiteJSON, &entry.Conf,
		&entry.SHA256, &entry.Version, &deletedAt, &expiresAt, &restored,
		&actor, &tool, &note); err != nil {
		return agentapi.SiteTrash{}, err
	}
	entry.DeletedAt = time.UnixMilli(deletedAt).UTC()
	entry.ExpiresAt = time.UnixMilli(expiresAt).UTC()
	entry.RestoredAt = timeOrNil(restored)
	entry.Actor = textOrEmpty(actor)
	entry.Tool = textOrEmpty(tool)
	entry.Note = textOrEmpty(note)
	entry.ETag = siteTrashETag(entry.ID, entry.Version)
	return entry, nil
}

// textOrEmpty and timeOrNil collapse a NULL column into the wire's zero value:
// the optional fields are omitted rather than sent as null.
func textOrEmpty(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func timeOrNil(ms *int64) *time.Time {
	if ms == nil {
		return nil
	}
	t := time.UnixMilli(*ms).UTC()
	return &t
}

// The ETags of this surface (§3.1, §7.1, §7.7). Each is a quoted strong
// validator built from immutable facts: the site's resource version, a version
// pair, the certificate's updated_at, a backup's (id, state, created_at), and a
// trash row's (id, version). The id is not escaped: ids are [a-z0-9_-] by
// construction, and a quote inside one would land in a response header.
func siteETag(id string, resourceVersion int) string {
	return fmt.Sprintf("\"site:%s:%d\"", id, resourceVersion)
}

func siteVersionETag(id string, version int) string {
	return fmt.Sprintf("\"sitever:%s:%d\"", id, version)
}

func siteCertificateETag(id string, updatedAt int64) string {
	return fmt.Sprintf("\"sitecert:%s:%d\"", id, updatedAt)
}

func siteBackupETag(id, state string, createdAt int64) string {
	return fmt.Sprintf("\"sitebak:%s:%s:%d\"", id, state, createdAt)
}

func siteTrashETag(id string, version int) string {
	return fmt.Sprintf("\"trash:%s:%d\"", id, version)
}

// decodeSiteDomains never returns nil: the JSON contract is an array, and a
// null would make a client crash on `.map` where an empty list is harmless.
func decodeSiteDomains(raw string) []string {
	var domains []string
	if err := json.Unmarshal([]byte(raw), &domains); err != nil || domains == nil {
		return []string{}
	}
	return domains
}
