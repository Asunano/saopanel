package api

// P3d-2: the site write surface. The read half is the generic agent read proxy
// (nodes_proxy.go) with "sites" in agentReadKinds; this file owns the exact
// mutations, so a site POST/PUT/DELETE can never turn into a buffered read.
//
// The agent checks the approval tool against its own route, so the table here
// is deliberately path-and-method exact: an unknown path or method answers 405
// instead of being forwarded for the agent to reject.

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
)

const (
	// agentSitesBase is the agent collection path shared by every site route.
	agentSitesBase = "/v1/sites"
	// The route words that name a route rather than a site id. "trash"
	// is reserved: the agent matches the collection before {id}, so a site may
	// not shadow it.
	agentSiteTrashSegment    = "trash"
	agentSiteVersionsSegment = "versions"
	agentSiteRestoreSegment  = "restore"
	// agentSiteCertificatesSegment names the child resource with three writes:
	// POST issues or renews a certificate and DELETE forgets the metadata
	// (P3c, sites.certificate.issue / sites.certificate), while PUT on its
	// "settings" sub-resource sets force_https/hsts. The same path is a read
	// via the generic proxy, so only those writes are mutations here.
	agentSiteCertificatesSegment = "certificates"
	// agentSiteSettingsSegment is the sub-resource of a certificate whose PUT
	// is the site update's force_https/hsts switch, not a certificate write.
	agentSiteSettingsSegment = "settings"
	// agentSiteBackupsSegment names the backup collection. POST creates one
	// archive synchronously and DELETE on an item retires one backup (P3c,
	// sites.backup / sites.backup.delete, both risk=write); GET stays a read
	// through the generic proxy. POST on the restore action restores one backup
	// (P3c, destructive); POST on clone creates a new site from it (P3c, write).
	agentSiteBackupsSegment = "backups"
	// agentSiteCloneSegment is the clone action under a backup item (P3c).
	agentSiteCloneSegment = "clone"
	// agentSiteProbeSegment is the one site POST that is not a write
	// (agent-api §9.2). It is matched before the write table and forwarded
	// without an approval, because it changes nothing on the node.
	agentSiteProbeSegment = "probe"
	// agentSitePreviewSegment is the collection's render-only POST (P3d-4):
	// the same SiteCreate a save carries, rendered against this node's
	// directories. It is matched before {id} and forwarded without an approval.
	agentSitePreviewSegment = "preview"
)

// agentReadPostHeaders is the read whitelist plus Content-Type. The probe and
// the preview are POSTs, but they carry no precondition and no idempotency key:
// nothing they send can change a row. The browser's X-Approval-Token is
// deliberately not here — neither route spends an approval, and forwarding the
// header would make the agent think one was offered.
var agentReadPostHeaders = append(append([]string{}, agentReadHeaders...), "Content-Type")

// agentSiteWrite is one allowed site mutation: the tool the signed approval
// names and the risk class the agent checks it against.
type agentSiteWrite struct{ tool, risk string }

// handleAgentSiteWrite proxies one site mutation. Node resolution and failure
// mapping are the read proxy's; this adds the exact route table, the 4 MiB body
// bound and an approval naming the route's tool and risk class.
//
// The two read-semantics POSTs are checked first and leave through their own
// handler: POST is their method, but neither is a sites.write route and neither
// may be given an approval.
func (o Options) handleAgentSiteWrite(w http.ResponseWriter, r *http.Request) {
	if agentPath, ok := agentSitePreviewPath(r); ok {
		o.handleAgentSitePreview(w, r, agentPath)
		return
	}
	if agentPath, ok := agentSiteProbePath(r); ok {
		o.handleAgentSiteProbe(w, r, agentPath)
		return
	}
	// Preview and probe are read-semantics POSTs and stay available to every
	// signed-in role; everything below is a write. The administrator gate comes
	// before the database-binding dispatch, the route table and the approval, so
	// an operator sees admin_required before any 405 or 413 can mask it.
	if !o.adminOK(w, r) {
		return
	}
	// The database binding mutations are their own exact pair (P4d-6). They are
	// checked before the site write table so a binding POST/DELETE can never be
	// mistaken for a site mutation or a buffered read.
	if route, ok := agentSiteDatabaseWritePath(r); ok {
		o.handleAgentSiteDatabaseWrite(w, r, route)
		return
	}
	agentPath, route, ok := agentSiteWritePath(r)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only the documented site write endpoints are proxied")
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	// The approval hash binds these exact bytes, so the body is buffered even
	// for DELETE: a destructive route carries its confirm field in the body.
	body, ok := readBoundedBody(w, r, agentWriteBodyMax, "the request body exceeds 4 MiB")
	if !ok {
		return
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method:    r.Method,
		NodeID:    id,
		Path:      agentPath,
		RawQuery:  r.URL.RawQuery,
		Header:    forwardAgentHeaders(r.Header, agentWriteHeaders),
		BodyBytes: body,
		Approval: &bff.ApprovalRequest{
			NodeID: id, Tool: route.tool, Risk: route.risk, Actor: agentWriteActor(r),
		},
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

// agentSiteProbePath rebuilds POST /v1/sites/{id}/probe. Only that exact
// two-segment shape is a probe: a deeper path, a dot segment or the reserved
// "trash" word is not a site, so it falls through to the write table and the
// 405 that names the documented mutations.
func agentSiteProbePath(r *http.Request) (string, bool) {
	if r.Method != http.MethodPost {
		return "", false
	}
	rest := chi.URLParam(r, "*")
	segs := strings.Split(rest, "/")
	if len(segs) != 2 || segs[1] != agentSiteProbeSegment {
		return "", false
	}
	if segs[0] == "" || segs[0] == "." || segs[0] == ".." ||
		segs[0] == agentSiteTrashSegment {
		return "", false
	}
	return agentSitesBase + "/" + rest, true
}

// agentSitePreviewPath rebuilds POST /v1/sites/preview. Only the exact
// collection word is the render route: a deeper path or a trailing slash is not,
// so it falls through to the write table and its 405.
func agentSitePreviewPath(r *http.Request) (string, bool) {
	if r.Method != http.MethodPost || chi.URLParam(r, "*") != agentSitePreviewSegment {
		return "", false
	}
	return agentSitesBase + "/" + agentSitePreviewSegment, true
}

// handleAgentSitePreview forwards the render. It has the probe's shape — a
// bounded body, no Approval, and the agent's own status/body — because both are
// read semantics under POST. The body is the SiteCreate the save would send.
func (o Options) handleAgentSitePreview(w http.ResponseWriter, r *http.Request, agentPath string) {
	o.handleAgentSiteReadPost(w, r, agentPath)
}

// handleAgentSiteProbe forwards the probe. The target is the agent's route, not
// this handler's; both read-semantics POSTs share the proxy below.
func (o Options) handleAgentSiteProbe(w http.ResponseWriter, r *http.Request, agentPath string) {
	o.handleAgentSiteReadPost(w, r, agentPath)
}

// handleAgentSiteReadPost proxies a site POST that changes nothing. The body and
// query pass through untouched, and the agent's JSON answer is the panel's
// answer. No Approval is set: the BFF mints no token, and no audit entry can
// claim a site changed.
func (o Options) handleAgentSiteReadPost(w http.ResponseWriter, r *http.Request, agentPath string) {
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	// The body is empty for a probe, but it is read through the same 4 MiB
	// bound as a write so a forwarded body can never be unbounded just because
	// the route is read-shaped.
	body, ok := readAgentWriteBody(w, r)
	if !ok {
		return
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method:    http.MethodPost,
		NodeID:    id,
		Path:      agentPath,
		RawQuery:  r.URL.RawQuery,
		Header:    forwardAgentHeaders(r.Header, agentReadPostHeaders),
		BodyBytes: body,
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

// agentSiteWritePath rebuilds the agent path from the wildcard and checks the
// exact method/path pair. A trailing slash names no route, so it is rejected
// rather than coerced into the collection.
func agentSiteWritePath(r *http.Request) (string, agentSiteWrite, bool) {
	rest := chi.URLParam(r, "*")
	agentPath := agentSitesBase
	if rest != "" {
		agentPath += "/" + rest
	}
	trailing := rest == "" && strings.HasSuffix(r.URL.Path, "/")
	route, ok := agentSiteWriteRoute(r.Method, rest, trailing)
	return agentPath, route, ok
}

// agentSiteWriteRoute maps one method plus the path after /v1/sites to its
// route. A segment is non-empty and not a dot entry; the collection has no
// segment at all. Every other shape is not a site write.
func agentSiteWriteRoute(method, rest string, trailing bool) (agentSiteWrite, bool) {
	if trailing {
		return agentSiteWrite{}, false
	}
	var segs []string
	if rest != "" {
		segs = strings.Split(rest, "/")
		for _, seg := range segs {
			if seg == "" || seg == "." || seg == ".." {
				return agentSiteWrite{}, false
			}
		}
	}
	switch method {
	case http.MethodPost:
		return agentSitePostRoute(segs)
	case http.MethodPut:
		switch {
		case len(segs) == 1 && segs[0] != agentSiteTrashSegment:
			return agentSiteWrite{bff.ApprovalToolSitesUpdate, bff.ApprovalRiskWrite}, true
		// PUT /v1/sites/{id}/certificates/settings is the force_https/hsts
		// sub-operation of a site update (P3c). The agent runs the same
		// six-step sites.update write — the flags are site columns, not
		// certificate metadata — so the panel mints the same tool and passes
		// If-Match through untouched. "trash" stays excluded from the site
		// position because the agent reserves it.
		case len(segs) == 3 && segs[0] != agentSiteTrashSegment &&
			segs[1] == agentSiteCertificatesSegment && segs[2] == agentSiteSettingsSegment:
			return agentSiteWrite{bff.ApprovalToolSitesUpdate, bff.ApprovalRiskWrite}, true
		}
	case http.MethodDelete:
		return agentSiteDeleteRoute(segs)
	}
	return agentSiteWrite{}, false
}

// agentSitePostRoute maps POST, the method with a create, a version restore, a
// trash restore, a certificate issue and the two backup actions. It is split out
// of agentSiteWriteRoute to keep that function inside the rule-9 budget.
func agentSitePostRoute(segs []string) (agentSiteWrite, bool) {
	switch {
	case len(segs) == 0:
		return agentSiteWrite{bff.ApprovalToolSitesCreate, bff.ApprovalRiskWrite}, true
	case len(segs) == 4 && segs[0] != agentSiteTrashSegment &&
		segs[1] == agentSiteVersionsSegment && segs[3] == agentSiteRestoreSegment &&
		positiveSiteVersion(segs[2]):
		return agentSiteWrite{bff.ApprovalToolSitesRestore, bff.ApprovalRiskWrite}, true
	case len(segs) == 3 && segs[0] == agentSiteTrashSegment &&
		segs[2] == agentSiteRestoreSegment:
		return agentSiteWrite{bff.ApprovalToolSitesRestore, bff.ApprovalRiskWrite}, true
	// POST /v1/sites/{id}/certificates issues or renews a certificate
	// synchronously (P3c, sites.certificate.issue), risk=write. "trash" stays
	// excluded from the site position.
	case len(segs) == 2 && segs[0] != agentSiteTrashSegment &&
		segs[1] == agentSiteCertificatesSegment:
		return agentSiteWrite{bff.ApprovalToolSitesCertificateIssue, bff.ApprovalRiskWrite}, true
	// POST /v1/sites/{id}/backups creates one archive (P3c). It is a write that
	// changes no site row, so the agent's approval class is write, not
	// destructive. "trash" stays excluded from the site position.
	case len(segs) == 2 && segs[0] != agentSiteTrashSegment &&
		segs[1] == agentSiteBackupsSegment:
		return agentSiteWrite{bff.ApprovalToolSitesBackup, bff.ApprovalRiskWrite}, true
	// POST /v1/sites/{id}/backups/{backup_id}/restore puts one archive's
	// configuration and root back (P3c). It is destructive: the agent's
	// verifier requires the body's confirm to name the backup, and the hash
	// binds those exact bytes, so only the tool/risk is set here.
	case len(segs) == 4 && segs[0] != agentSiteTrashSegment &&
		segs[1] == agentSiteBackupsSegment && segs[3] == agentSiteRestoreSegment:
		return agentSiteWrite{bff.ApprovalToolSitesBackupRestore,
			bff.ApprovalRiskDestructive}, true
	// POST /v1/sites/{id}/backups/{backup_id}/clone creates a new site from
	// the archive (P3c, sites.backup.clone, risk=write). It writes a new site
	// but neither mutates nor destroys the source or the backup, so the body
	// is forwarded untouched for the agent's create validation.
	case len(segs) == 4 && segs[0] != agentSiteTrashSegment &&
		segs[1] == agentSiteBackupsSegment && segs[3] == agentSiteCloneSegment:
		return agentSiteWrite{bff.ApprovalToolSitesBackupClone,
			bff.ApprovalRiskWrite}, true
	}
	return agentSiteWrite{}, false
}

// agentSiteDeleteRoute maps DELETE, the method with the most shapes: the item
// delete and the trash purge destroy a site row, while the two child deletes
// retire one catalogue entry each and stay risk=write.
func agentSiteDeleteRoute(segs []string) (agentSiteWrite, bool) {
	if len(segs) == 1 && segs[0] != agentSiteTrashSegment {
		return agentSiteWrite{bff.ApprovalToolSitesDelete, bff.ApprovalRiskDestructive}, true
	}
	if len(segs) == 2 && segs[0] == agentSiteTrashSegment {
		return agentSiteWrite{bff.ApprovalToolSitesDelete, bff.ApprovalRiskDestructive}, true
	}
	// DELETE /v1/sites/{id}/certificates forgets metadata only (P3c): the
	// certificate and key under state/certs/ survive, so the route is a write,
	// not a destructive delete. "trash" stays excluded from the site position
	// because the agent reserves it.
	if len(segs) == 2 && segs[0] != agentSiteTrashSegment &&
		segs[1] == agentSiteCertificatesSegment {
		return agentSiteWrite{bff.ApprovalToolSitesCertificate, bff.ApprovalRiskWrite}, true
	}
	// DELETE /v1/sites/{id}/backups/{backup_id} retires one backup row and
	// removes its archive (P3c). The site row is untouched and the backup is
	// disposable panel-owned state, so the class is write, matching the agent's
	// sites.backup.delete. "trash" stays excluded for the same reason.
	if len(segs) == 3 && segs[0] != agentSiteTrashSegment &&
		segs[1] == agentSiteBackupsSegment {
		return agentSiteWrite{bff.ApprovalToolSitesBackupDelete, bff.ApprovalRiskWrite}, true
	}
	return agentSiteWrite{}, false
}

// positiveSiteVersion matches the agent's parseSiteRestoreVersion: an integer
// above zero, so "0", "-1" and "abc" are not versions to restore.
func positiveSiteVersion(raw string) bool {
	version, err := strconv.Atoi(raw)
	return err == nil && version > 0
}
