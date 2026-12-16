package agentcore

// P3b-3/P3b-4: the routing edge of the site write surface. The read handlers and
// the row mapping stay in api_sites.go/api_sites_read.go; this file only decides
// which method a site path accepts and hands the write to runWrite, the shared
// method -> idempotency -> approval -> handler pipeline (api_files_write.go).
//
// Six routes existed before P3c: POST /v1/sites creates (P3b-3), PUT
// /v1/sites/{id} replaces (P3b-4), POST /v1/sites/{id}/versions/{version}/restore
// re-applies an old configuration (P3b-5), DELETE /v1/sites/{id} moves one site
// to the trash (P3b-6), POST /v1/sites/trash/{trash_id}/restore brings it back
// and DELETE /v1/sites/trash/{trash_id} purges one entry. P3c adds POST
// /v1/sites/{id}/certificates, the synchronous issue/renew
// (site_certificate_issue.go), DELETE /v1/sites/{id}/certificates, the
// metadata-only removal (site_certificate_write.go), POST /v1/sites/{id}/backups,
// the synchronous archive creation (site_backup.go), and DELETE
// /v1/sites/{id}/backups/{backup_id}, the retirement of one backup
// (site_backup_delete.go). The certificate children also carry
// PUT /v1/sites/{id}/certificates/settings (P3c), the force_https/hsts switch,
// which is the site update's tool rather than the certificate one. The
// remaining per-site methods arrive with their own rounds; they will be routed
// from here rather than growing routeSites in api_sites.go.

import "net/http"

// writeToolMethod is the method gate runWrite enforces (api_idem.go). The site
// surface registers its own tools here instead of editing the file-write table:
// sites.create and sites.restore are POSTs, sites.update a PUT and the two
// sites.delete routes a DELETE. The remaining site rounds register the same way,
// so the site surface's methods stay with the site routes.
func init() {
	writeToolMethod[apiToolSitesCreate] = http.MethodPost
	writeToolMethod[apiToolSitesUpdate] = http.MethodPut
	writeToolMethod[apiToolSitesRestore] = http.MethodPost
	// The item delete and the trash purge share sites.delete; the method is
	// the same, and which resource the route targets is the path's business.
	writeToolMethod[apiToolSitesDelete] = http.MethodDelete
	// sites.certificate is the certificate metadata delete (forget the row,
	// keep state/certs/); the issue/renew POST is its own token and method
	// (P3c), so the two cannot authorise each other.
	writeToolMethod[apiToolSitesCertificate] = http.MethodDelete
	writeToolMethod[apiToolSitesCertificateIssue] = http.MethodPost
	// sites.backup creates one archive synchronously (P3c).
	writeToolMethod[apiToolSitesBackup] = http.MethodPost
	// sites.backup.clone creates a new site from one archive (P3c); it is its
	// own token so a backup approval can never authorise a create.
	writeToolMethod[apiToolSitesBackupClone] = http.MethodPost
	// sites.backup.restore puts one archive's configuration and root back
	// (P3c). It is destructive: the body's confirm must name the backup.
	writeToolMethod[apiToolSitesBackupRestore] = http.MethodPost
	// sites.backup.delete retires one backup row (P3c); the child id in the
	// path names the row, so the method and the tool are the route's.
	writeToolMethod[apiToolSitesBackupDelete] = http.MethodDelete
}

// siteWriteReady is the fail-closed gate of every site write. A node without
// its agent database has no row to write, and a server without a SiteManager
// (a bare test fixture, or an agent that failed to build one) cannot render or
// prove a configuration. Both answer 503 sites_unavailable, the same code the
// read surface uses, so a client sees one capability, not two.
func (s *APIServer) siteWriteReady(w http.ResponseWriter, rid string) bool {
	if s.db != nil && s.agent != nil && s.agent.site != nil {
		return true
	}
	writeAPIError(w, http.StatusServiceUnavailable, "sites_unavailable",
		"the agent site store is not configured", rid)
	return false
}

// routeSiteCollection splits the two meanings of /v1/sites: GET is the P3a
// list, POST is the P3b-3 create. The readiness gate runs before runWrite so a
// node without the site store answers sites_unavailable rather than failing
// later in the approval or idempotency layer with a code about a dependency
// the caller cannot act on.
//
// runWrite's method gate reads writeToolMethod; this file registers
// sites.create as a POST at init (above), so the file-write table stays the
// file surface's own.
func (s *APIServer) routeSiteCollection(w http.ResponseWriter, r *http.Request, rid string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleSiteList(w, r, rid)
	case http.MethodPost:
		if !s.siteWriteReady(w, rid) {
			return
		}
		s.runWrite(w, r, apiToolSitesCreate, rid, s.handleSiteCreate)
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, POST")
	}
}

// routeSiteItem splits the meanings of /v1/sites/{id}: GET is the P3a read, PUT
// is the P3b-4 full replace and DELETE is the P3b-6 archive. The id is captured
// from the path and passed to the handler, so the handler never has to re-parse
// the URL and the target of the write is decided by the route alone.
//
// The readiness gate runs before runWrite for the same reason the create's
// does: a node without the site store answers sites_unavailable, not a code
// about a dependency from a later layer.
func (s *APIServer) routeSiteItem(w http.ResponseWriter, r *http.Request, id, rid string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleSiteGet(w, r, id, rid)
	case http.MethodPut:
		if !s.siteWriteReady(w, rid) {
			return
		}
		s.runWrite(w, r, apiToolSitesUpdate, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleSiteUpdate(w, r, id, rid)
			})
	case http.MethodDelete:
		if !s.siteWriteReady(w, rid) {
			return
		}
		s.runWrite(w, r, apiToolSitesDelete, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleSiteDelete(w, r, id, rid)
			})
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, PUT, DELETE")
	}
}

// routeSiteCertificate splits /v1/sites/{id}/certificates: GET is the P3a
// single-resource read, POST is P3c's synchronous issue/renew (its own tool,
// sites.certificate.issue), and DELETE is P3c's metadata-only removal. Both
// writes run through runWrite, so the method gate, idempotency and approval all
// apply; the certificate has no resource version, so there is no If-Match to
// enforce here.
//
// The readiness gate differs by method. The delete is metadata-only, so the
// read gate (agent database) is enough. The POST may have to render and apply a
// configuration when it flips TLS on, so it uses siteWriteReady and a node
// without the SiteManager answers sites_unavailable before the issuer runs.
func (s *APIServer) routeSiteCertificate(w http.ResponseWriter, r *http.Request, id, rid string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleSiteCertificate(w, r, id, rid)
	case http.MethodPost:
		if !s.siteWriteReady(w, rid) {
			return
		}
		s.runWrite(w, r, apiToolSitesCertificateIssue, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleSiteCertificateIssue(w, r, id, rid)
			})
	case http.MethodDelete:
		if !s.siteStoreReady(w, rid) {
			return
		}
		s.runWrite(w, r, apiToolSitesCertificate, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleSiteCertificateDelete(w, r, id, rid)
			})
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, POST, DELETE")
	}
}

// routeSiteCertificatePath splits the two shapes under
// /v1/sites/{id}/certificates: the certificate itself (rest empty) and its
// settings sub-resource (rest == ["settings"], P3c). It exists so api_sites.go
// stays at its line budget and so a deeper path is this surface's 404 instead
// of a fall-through to another dispatcher.
func (s *APIServer) routeSiteCertificatePath(w http.ResponseWriter, r *http.Request,
	id string, rest []string, rid string) {
	switch {
	case len(rest) == 0:
		s.routeSiteCertificate(w, r, id, rid)
	case len(rest) == 1 && rest[0] == siteRouteCertificateSettings:
		s.routeSiteCertificateSettings(w, r, id, rid)
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	}
}

// routeSiteCertificateSettings owns PUT /v1/sites/{id}/certificates/settings,
// the force_https/hsts switch (P3c). It is the site update's tool — the flags
// are site columns, not certificate metadata — so runWrite's method gate reads
// sites.update as a PUT and the approval is the one a replace would spend.
//
// The readiness gate is the write one: the handler renders the configuration
// and applies it, so it needs both the agent database and the SiteManager. A
// node missing either answers sites_unavailable, not half a write.
func (s *APIServer) routeSiteCertificateSettings(w http.ResponseWriter, r *http.Request,
	id, rid string) {
	switch r.Method {
	case http.MethodPut:
		if !s.siteWriteReady(w, rid) {
			return
		}
		s.runWrite(w, r, apiToolSitesUpdate, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleSiteCertificateSettings(w, r, id, rid)
			})
	default:
		writeMethodNotAllowed(w, rid, "PUT")
	}
}

// routeSiteBackups splits /v1/sites/{id}/backups: GET is the P3a catalogue
// read, POST is P3c's synchronous archive creation. POST runs through runWrite
// with sites.backup (risk=write, api_approval.go), so the method gate,
// idempotency and approval all apply. There is no If-Match here: a backup does
// not mutate the site, and the archive is a snapshot of whatever the lock sees.
//
// The readiness gate is the write one: the handler needs both the agent
// database and the SiteManager (ConfDir and the root to archive), and a node
// missing either must answer sites_unavailable, not half a backup.
func (s *APIServer) routeSiteBackups(w http.ResponseWriter, r *http.Request, id, rid string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleSiteBackups(w, r, id, rid)
	case http.MethodPost:
		if !s.siteWriteReady(w, rid) {
			return
		}
		s.runWrite(w, r, apiToolSitesBackup, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleSiteBackupCreate(w, r, id, rid)
			})
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, POST")
	}
}

// routeSiteBackupItem owns /v1/sites/{id}/backups/{backup_id}: GET is the P3a
// single-backup read, DELETE is P3c's retirement of one backup. DELETE runs
// through runWrite with sites.backup.delete (risk=write, api_approval.go), so
// the method gate, idempotency and approval all apply; the optional confirm is
// the handler's own check, not a precondition — a backup row has no concurrency
// version, and the ETag the read surface derives changes by this very write.
//
// The readiness gate is the store one, not siteWriteReady: the handler reads a
// row and unlinks the archive path that row names, so it never needs the
// SiteManager's ConfDir or root. A node whose manager failed to build can still
// retire a catalogue entry, and only a missing agent database answers
// sites_unavailable.
func (s *APIServer) routeSiteBackupItem(w http.ResponseWriter, r *http.Request,
	id, backupID, rid string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleSiteBackupGet(w, r, id, backupID, rid)
	case http.MethodDelete:
		if !s.siteStoreReady(w, rid) {
			return
		}
		s.runWrite(w, r, apiToolSitesBackupDelete, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleSiteBackupDelete(w, r, id, backupID, rid)
			})
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, DELETE")
	}
}

// routeSiteBackupPath splits /v1/sites/{id}/backups/{backup_id}[/restore|clone]:
// one trailing segment is the item read/delete, two with the restore or clone
// word are those actions, and anything deeper is this surface's 404. It lives
// here so routeSiteChild stays a kind switch rather than an action switch.
func (s *APIServer) routeSiteBackupPath(w http.ResponseWriter, r *http.Request,
	id string, rest []string, rid string) {
	switch {
	case len(rest) == 1:
		s.routeSiteBackupItem(w, r, id, rest[0], rid)
	case len(rest) == 2 && rest[1] == siteRouteRestore:
		s.routeSiteBackupRestore(w, r, id, rest[0], rid)
	case len(rest) == 2 && rest[1] == siteRouteClone:
		s.routeSiteBackupClone(w, r, id, rest[0], rid)
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	}
}

// routeSiteBackupRestore owns POST /v1/sites/{id}/backups/{backup_id}/restore
// (P3c). The tool is destructive (toolRiskTable, api_approval.go), so the
// verifier requires the body's confirm to name the backup before the token is
// consumed; POST is the only method, and every other one is a 405 that says so.
//
// The readiness gate is the write one: the handler applies a configuration and
// copies the root, so it needs both the agent database and the SiteManager.
func (s *APIServer) routeSiteBackupRestore(w http.ResponseWriter, r *http.Request,
	id, backupID, rid string) {
	switch r.Method {
	case http.MethodPost:
		if !s.siteWriteReady(w, rid) {
			return
		}
		s.runWrite(w, r, apiToolSitesBackupRestore, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleSiteBackupRestore(w, r, id, backupID, rid)
			})
	default:
		writeMethodNotAllowed(w, rid, "POST")
	}
}

// routeSiteBackupClone owns POST /v1/sites/{id}/backups/{backup_id}/clone
// (P3c). It creates a new site, so the tool is its own (sites.backup.clone,
// risk=write): the source site and the archive are read-only, and an approval
// for a backup/restore/delete must not create a site. POST is the only method.
//
// The readiness gate is the write one: the handler renders a configuration and
// copies the archived root into a new site root, so it needs both the agent
// database and the SiteManager.
func (s *APIServer) routeSiteBackupClone(w http.ResponseWriter, r *http.Request,
	id, backupID, rid string) {
	switch r.Method {
	case http.MethodPost:
		if !s.siteWriteReady(w, rid) {
			return
		}
		s.runWrite(w, r, apiToolSitesBackupClone, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleSiteBackupClone(w, r, id, backupID, rid)
			})
	default:
		writeMethodNotAllowed(w, rid, "POST")
	}
}

// routeSiteTrashItem owns DELETE /v1/sites/trash/{trash_id}. The trash shelf
// has no read of a single entry, so DELETE is the only method that exists here;
// anything else is a 405 that names it.
//
// The readiness gate is the write one: a purge needs the agent database for the
// row and a SiteManager for the file, and a node missing either must answer
// sites_unavailable rather than deleting half of an entry.
func (s *APIServer) routeSiteTrashItem(w http.ResponseWriter, r *http.Request, trashID, rid string) {
	switch r.Method {
	case http.MethodDelete:
		if !s.siteWriteReady(w, rid) {
			return
		}
		s.runWrite(w, r, apiToolSitesDelete, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleSiteTrashPurge(w, r, trashID, rid)
			})
	default:
		writeMethodNotAllowed(w, rid, "DELETE")
	}
}

// routeSiteTrashRestore owns POST /v1/sites/trash/{trash_id}/restore. It is
// matched before routeSiteTrashItem so the action is never read as a deeper
// purge path, and POST is the only method it has: the trash shelf has no
// single-entry read and no other verb changes an entry's lifecycle.
//
// The readiness gate runs before runWrite for the same reason the other site
// writes do: a node without the site store answers sites_unavailable, not a
// code about a dependency from a later layer.
func (s *APIServer) routeSiteTrashRestore(w http.ResponseWriter, r *http.Request,
	trashID, rid string) {
	switch r.Method {
	case http.MethodPost:
		if !s.siteWriteReady(w, rid) {
			return
		}
		s.runWrite(w, r, apiToolSitesRestore, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleSiteTrashRestore(w, r, trashID, rid)
			})
	default:
		writeMethodNotAllowed(w, rid, "POST")
	}
}

// routeSiteVersionRestore owns POST
// /v1/sites/{id}/versions/{version}/restore. The path has no read meaning: the
// version GET lives one segment shorter, so every other method here is a 405
// that names POST rather than a fall-through to the version read.
//
// The readiness gate runs before runWrite for the same reason the create's
// does: a node without the site store answers sites_unavailable, not a code
// about a dependency from a later layer.
func (s *APIServer) routeSiteVersionRestore(w http.ResponseWriter, r *http.Request,
	id, rawVersion, rid string) {
	switch r.Method {
	case http.MethodPost:
		if !s.siteWriteReady(w, rid) {
			return
		}
		s.runWrite(w, r, apiToolSitesRestore, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleSiteRestore(w, r, id, rawVersion, rid)
			})
	default:
		writeMethodNotAllowed(w, rid, "POST")
	}
}
