package agentcore

// P4b-2: the read side of the node's installed-app ledger (agent-api §9.3).
// The rows live in the agent database (migrations/node/0007_appstore.sql) and
// are read through internal/core/appstorerepo; the manifest cache which fills
// them is P4b-2's service and is not served here.
//
// Served here: GET /v1/apps and GET /v1/apps/{id}. Both are plain reads of the
// ledger, so neither needs an approval token and neither is a long task. The
// list has no cursor (the ledger is the set of installed apps, not a history),
// and a deeper path under an app id is 404 unless it is one of the six
// lifecycle actions, which api_apps_write.go claims. The signed index status
// (api_apps_index.go) is matched before {id}, because "index" is a reserved
// segment, and so is POST /v1/apps/index/refresh, the one write of that
// reserved segment; the index config routes are later milestones and are not
// claimed here.
//
// database/sql is deliberately absent (lint-arch rule 10 keeps transport and
// SQL apart): the repository is built from the node database in NewAPIServer
// and this file only calls List/Get on it.

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"saopanel/internal/core/appstorerepo"
	"saopanel/internal/core/store"
	"saopanel/pkg/agentapi"
)

const apiPathApps = "/v1/apps"

// routeApps dispatches the whole app surface. It reports false only for a path
// outside the prefix, so route can keep answering its own 404.
func (s *APIServer) routeApps(w http.ResponseWriter, r *http.Request, rid string) bool {
	if r.URL.Path == apiPathApps {
		if requireGET(w, r, rid) {
			s.handleAppList(w, r, rid)
		}
		return true
	}
	// Reserved before the {id} split: /v1/apps/catalog is the installable
	// catalogue, not the installation whose id happens to be "catalog".
	if r.URL.Path == apiPathAppsCatalog {
		if requireGET(w, r, rid) {
			s.handleAppCatalog(w, r, rid)
		}
		return true
	}
	// Reserved before the {id} split: /v1/apps/index is the index status, not
	// the installation whose id happens to be "index".
	if r.URL.Path == apiPathAppsIndex {
		if requireGET(w, r, rid) {
			s.handleAppIndex(w, r, rid)
		}
		return true
	}
	// The index surface's one write. It is claimed before appPathSegments, which
	// would answer 404 for a third segment; the handler owns its 405, so a GET
	// here is a method error rather than the status read.
	if r.URL.Path == apiPathAppsIndexRefresh {
		s.handleAppIndexRefresh(w, r, rid)
		return true
	}
	segs, ok := appPathSegments(r.URL.Path)
	if !ok {
		return false
	}
	switch len(segs) {
	case 1:
		if requireGET(w, r, rid) {
			s.handleAppGet(w, r, rid, segs[0])
		}
	case 2:
		s.routeAppAction(w, r, rid, segs[0], segs[1])
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	}
	return true
}

// appPathSegments splits what follows /v1/apps/. The second result is false
// only for a path outside the surface. A trailing slash, an empty segment or a
// path deeper than {id}/{action} returns a nil segment list with true: the path
// is still claimed, and the caller answers 404 instead of letting the file
// router read it.
func appPathSegments(p string) ([]string, bool) {
	rest, ok := strings.CutPrefix(p, apiPathApps+"/")
	if !ok {
		return nil, false
	}
	segs := strings.Split(rest, "/")
	if len(segs) > 2 {
		return nil, true
	}
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." {
			return nil, true
		}
	}
	return segs, true
}

// handleAppList answers GET /v1/apps. The repository orders by id and returns
// every row, so the order is stable across two agents and has_more is false:
// there is no page to continue from.
func (s *APIServer) handleAppList(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.appStoreReady(w, rid) {
		return
	}
	rows, err := s.apps.List(r.Context())
	if err != nil {
		s.writeAppStoreError(w, rid, "list apps", err)
		return
	}
	items := make([]agentapi.App, 0, len(rows))
	for _, rec := range rows {
		items = append(items, apiApp(rec))
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK:   true,
		Data: agentapi.AppList{Items: items, HasMore: false},
		// The list is a snapshot of a set with no version of its own; ETag
		// caching is per app (§7.1), which is where If-None-Match lives.
		RequestID: rid,
	})
}

// handleAppGet answers GET /v1/apps/{id}. An unknown id is 404 app_not_found,
// never an empty App a caller could read as "not installed yet". A hit carries
// the row's ETag and a matching If-None-Match is a bodyless 304.
func (s *APIServer) handleAppGet(w http.ResponseWriter, r *http.Request, rid, id string) {
	if !s.appStoreReady(w, rid) {
		return
	}
	rec, err := s.apps.Get(r.Context(), id)
	if err != nil {
		if errors.Is(err, appstorerepo.ErrNotFound) {
			writeAPIError(w, http.StatusNotFound, "app_not_found",
				"no app with that id is installed on this node", rid)
			return
		}
		s.writeAppStoreError(w, rid, "get app "+id, err)
		return
	}
	writeAppCached(w, r, rid, rec.ETag(), apiApp(rec))
}

// newAppStore builds the installed-app repository from the node database and
// the agent's own id. A server without a node database has no ledger, so it
// gets nil: an empty list would read as "no apps installed" instead of "the
// store is missing".
func newAppStore(db *store.DB, nodeID string, now func() time.Time) *appstorerepo.Repo {
	if db == nil {
		return nil
	}
	return appstorerepo.New(db.SQL(), nodeID, now)
}

// appStoreReady is the fail-closed gate for every app read.
func (s *APIServer) appStoreReady(w http.ResponseWriter, rid string) bool {
	if s.apps != nil {
		return true
	}
	writeAPIError(w, http.StatusServiceUnavailable, "apps_unavailable",
		"the agent app store is not configured", rid)
	return false
}

// writeAppStoreError keeps the repository error in the agent log. The message
// may name the database file, so the client gets a stable code instead.
func (s *APIServer) writeAppStoreError(w http.ResponseWriter, rid, what string, err error) {
	s.log.Error("agent api: "+what+" failed", "err", err)
	writeAPIError(w, http.StatusInternalServerError, "internal",
		"cannot read the app store", rid)
}

// writeAppCached writes one single-resource read with its validator: the ETag
// header always, a bodyless 304 on a match, else the envelope. Every
// single-resource app read ends here, so the If-None-Match rule cannot drift.
func writeAppCached(w http.ResponseWriter, r *http.Request, rid, etag string, data any) {
	w.Header().Set("ETag", etag)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: data, RequestID: rid})
}

// apiApp maps a ledger row to the wire DTO. The two version numbers keep their
// §7.6 meanings: Version is resource_version (and the ETag number), AppVersion
// is the application version. A nil capability list is normalised to [] so the
// field is an array on the wire even for a row a caller built without one.
func apiApp(rec appstorerepo.Record) agentapi.App {
	caps := rec.Capabilities
	if caps == nil {
		caps = []string{}
	}
	return agentapi.App{
		ID:           rec.ID,
		AppVersion:   rec.Version,
		Version:      rec.ResourceVersion,
		ETag:         rec.ETag(),
		Build:        rec.Build,
		VersionDir:   rec.VersionDir,
		State:        string(rec.State),
		Unit:         rec.Unit,
		Capabilities: caps,
		Message:      rec.Message,
		UpdatedAt:    rec.UpdatedAt,
	}
}
