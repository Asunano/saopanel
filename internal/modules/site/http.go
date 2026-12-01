package site

// The HTTP surface: list, save, delete, probe, preview.
//
// Nothing here accepts a port, a config body or a path from the browser that
// the model would not accept: the save path renders the file itself, and the
// agent re-checks the root. A request can name a site; it cannot name a file.

import (
	"encoding/json"
	"io"
	"net/http"

	sitemodel "saopanel/internal/site"
)

func (m *Module) handleList(w http.ResponseWriter, r *http.Request) {
	res, err := m.List(r.Context())
	if err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) handleSave(w http.ResponseWriter, r *http.Request) {
	var in sitemodel.Site
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	// The id in the path wins, so a rename cannot silently create a second site.
	if id := pathID(r); id != "" {
		in.ID = id
	}
	v, warnings, err := m.Save(r.Context(), in)
	if err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"site": m.decorate(r, v), "warnings": warnings})
}

// decorate re-reads the annotation for one row so the page updates in place
// instead of guessing at what nginx now thinks.
func (m *Module) decorate(r *http.Request, v sitemodel.Site) sitemodel.Site {
	if one, err := m.Get(r.Context(), v.ID); err == nil {
		return one
	}
	return v
}

func (m *Module) handleDelete(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	if r.URL.Query().Get("confirm") != id {
		writeError(w, http.StatusUnprocessableEntity, CodeConfirmRequired,
			"confirm must equal the site id")
		return
	}
	if err := m.Delete(r.Context(), id); err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (m *Module) handleProbe(w http.ResponseWriter, r *http.Request) {
	p, err := m.Probe(r.Context(), pathID(r))
	if err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"probe": p})
}

func (m *Module) handlePreview(w http.ResponseWriter, r *http.Request) {
	var in sitemodel.Site
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	conf, err := m.Preview(r.Context(), in.ID, in)
	if err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"conf": conf})
}

// pathID reads the {id} wildcard. This module serves a plain http.ServeMux, so
// the value lives in PathValue.
func pathID(r *http.Request) string { return r.PathValue("id") }

// writeSiteError maps a failure onto a status the form can act on.
//
// The split that matters: "your site is wrong" is 422, "this host cannot do it"
// is 409 or 503. A missing nginx is not a bad request, and telling the operator
// to fix the form would send them to the wrong place.
func writeSiteError(w http.ResponseWriter, err error) {
	var coded interface{ Code() string }
	switch {
	case isNotFound(err):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
		return
	case !asCoded(err, &coded):
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	writeError(w, statusFor(coded.Code()), coded.Code(), err.Error())
}

func statusFor(code string) int {
	switch code {
	case CodeVersionNotFound, CodeTrashNotFound, CodeSiteNotFound, CodeCertificateNotFound, CodeBackupNotFound:
		return http.StatusNotFound
	case CodeDatabaseServerNotFound, CodeDatabaseNotFound, CodeDatabaseBindingNotFound:
		return http.StatusNotFound
	case CodeAdminRequired:
		return http.StatusForbidden
	case CodeTrashExpired:
		return http.StatusGone
	case "domain_taken", "include_conflict", CodeSiteBusy,
		CodeReconcileNeeded, CodeSiteExists, CodeVersionIsCurrent, CodeTLSRequired,
		CodeBackupNotReady, CodeBackupBusy, CodeBackupSiteIncomplete, CodeRootExists:
		// The site is the same one that is already busy. The request is in
		// conflict with the state of the site, not with the shape of the
		// request, so it is a 409 and not a 422.
		return http.StatusConflict
	case CodeNoAgent, "nginx_missing", CodeNoStore, CodeBackupUnavailable, CodeJobsUnavailable,
		CodeDatabaseBindingStore, CodeBackupDBUnavailable:
		return http.StatusServiceUnavailable
	case CodeBackupRemote:
		return http.StatusUnprocessableEntity
	case CodeBackupDBFailed:
		return http.StatusBadGateway
	case CodeDatabaseBindingInvalid:
		return http.StatusUnprocessableEntity
	case CodeInsufficientDisk:
		return http.StatusInsufficientStorage
	case CodeBackupFailed, "write_failed", "root_failed", "log_dir_failed", "snapshot_failed",
		"read_failed", "delete_failed", "include_failed", "internal":
		return http.StatusInternalServerError
	default:
		// nginx_test_failed, nginx_reload_failed, rollback_invalid, args_invalid,
		// every model error: the request described something nginx would not take.
		return http.StatusUnprocessableEntity
	}
}

// writeJSON and writeError mirror the transport's envelope, so a client parses
// one shape for every endpoint without this module importing the api package.
func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"ok":    false,
		"error": map[string]string{"code": code, "message": msg},
	})
}
