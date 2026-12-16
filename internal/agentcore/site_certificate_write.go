package agentcore

// P3c: DELETE /v1/sites/{id}/certificates — forget one site's certificate
// metadata.
//
// The endpoint removes the sp_site_certificates row and nothing else. The
// certificate and the private key live under state/certs/ (agent-api §7.7) and
// are never touched here: the row is the agent's claim about a certificate, the
// files are the material the operator may still be serving. A delete that also
// unlinked the key would make one API call destroy a secret, which is the
// certificate service's business, not the metadata route's. A site deleted into
// the trash can be restored precisely because its cert files survive.
//
// The route is a method on the existing read path (GET /v1/sites/{id}/
// certificates), so it is routed from api_sites_write.go and runs through
// runWrite: method gate, idempotency, approval, then this handler. There is no
// If-Match and no confirm. The certificate has no resource_version — updated_at
// is its only mutable fact and the ETag derived from it (§7.7) — and this round
// classifies the tool as risk=write (api_approval.go's table), so §4.7's
// destructive confirm does not apply.

import (
	"errors"
	"net/http"

	"saopanel/internal/core/siterepo"
	"saopanel/pkg/agentapi"
)

// handleSiteCertificateDelete answers DELETE /v1/sites/{id}/certificates. The
// order is parent, child, then delete: an unknown site is 404 site_not_found,
// a site that never had a certificate is 404 certificate_not_found, and only a
// row that exists is removed. The child read is not redundant: it is what makes
// "this site has no certificate" a stable code instead of an ambiguous success,
// and it keeps a repeated delete answering 404 rather than pretending a second
// row was removed.
func (s *APIServer) handleSiteCertificateDelete(w http.ResponseWriter, r *http.Request,
	id, rid string) {
	repo := siterepo.New(s.db.SQL(), s.agent.NodeID(), s.now)
	if _, err := repo.GetSite(r.Context(), id); err != nil {
		if errors.Is(err, siterepo.ErrNotFound) {
			writeSiteNotFound(w, rid)
			return
		}
		s.writeSiteCertificateDeleteError(w, rid, "site lookup", err)
		return
	}
	if _, err := repo.GetCertificate(r.Context(), id); err != nil {
		if errors.Is(err, siterepo.ErrNotFound) {
			writeAPICertificateNotFound(w, rid)
			return
		}
		s.writeSiteCertificateDeleteError(w, rid, "certificate lookup", err)
		return
	}
	if err := repo.DeleteCertificate(r.Context(), id); err != nil {
		// The row can disappear between the lookup and the delete only through
		// another process; answer the same 404 rather than a 500 the caller
		// cannot act on.
		if errors.Is(err, siterepo.ErrNotFound) {
			writeAPICertificateNotFound(w, rid)
			return
		}
		s.writeSiteCertificateDeleteError(w, rid, "certificate delete", err)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: agentapi.SiteCertificateDeleteResult{Removed: true},
		RequestID: rid,
	})
}

// writeAPICertificateNotFound is the child 404 the read surface already answers,
// repeated here so a delete of a certificate that was never recorded names the
// same code: certificate_not_found, not site_not_found and not an empty success.
func writeAPICertificateNotFound(w http.ResponseWriter, rid string) {
	writeAPIError(w, http.StatusNotFound, "certificate_not_found",
		"this site has no certificate record", rid)
}

// writeSiteCertificateDeleteError keeps the SQL error in the agent log. The
// driver's message may name the database file, so the wire gets a stable code.
func (s *APIServer) writeSiteCertificateDeleteError(w http.ResponseWriter, rid,
	what string, err error) {
	s.log.Error("agent api: site certificate delete "+what, "err", err, "request_id", rid)
	writeAPIError(w, http.StatusInternalServerError, "internal",
		"cannot remove the certificate record", rid)
}
