package agentcore

// P4b-3: the app lifecycle write surface (agent-api §9.3).
//
// Served here: POST /v1/apps/{id}/{action} for install, upgrade, start, stop,
// reload and uninstall. An action is a node job, not an inline call: an install
// downloads a version directory and rewrites a unit, so the request only queues
// the work through internal/core/jobrepo and answers 202 with the job id. The
// executor that performs it is P4b-4; until that lands the row stays queued and
// the runner, which has no appstore handler yet, fails it. That is why this file
// never claims the action succeeded: the answer says "queued", nothing more.
//
// Every action enters runWrite, the shared method -> idempotency -> approval ->
// handler pipeline. install/upgrade/uninstall carry apps.install and
// start/stop/reload apps.lifecycle; all six are risk=write, uninstall included
// (the reasoning is in the tool-id comment below).
//
// database/sql stays absent (lint-arch rule 10): the job repository is built
// from s.db through jobsRepo and the ledger is read through s.apps.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"saopanel/internal/core/appstorerepo"
	"saopanel/internal/core/jobrepo"
	"saopanel/pkg/agentapi"
)

// Tool ids of the app lifecycle (§9.3). They live with the routes that use them
// rather than in api_approval.go's tool block: that file is at the 400-line
// budget (lint-arch rule 8), and adding a domain's ids there would need a split
// of the registry first. toolRisk (api_approval.go) therefore has no table entry
// for them and falls back to risk=write, which is what both must be, uninstall
// included until a client can mint a destructive token with confirm=<app id>
// (P4b-4). TestAPIAppToolRisk pins that fallback.
const (
	apiToolAppsInstall   = "apps.install"
	apiToolAppsLifecycle = "apps.lifecycle"
)

const (
	appActionInstall   = "install"
	appActionUpgrade   = "upgrade"
	appActionStart     = "start"
	appActionStop      = "stop"
	appActionReload    = "reload"
	appActionUninstall = "uninstall"

	// appJobKindPrefix is the job kind's family; the suffix is the action word.
	// The kind the row is created with is built by appJobKind here, and the busy
	// check looks for this prefix rather than one kind, so the two cannot drift.
	appJobKindPrefix = "appstore."

	// appActionPriority is the panel's manual tier: an app action is a click and
	// jobrepo's queue is priority DESC, so it must not sort below an automatic
	// snapshot. jobrepo has no named priorities; this is the one place the
	// number is explained.
	appActionPriority = 2

	// appActionRuntimeMaxSec is the lifecycle job's budget. An install downloads
	// a package and can take minutes, so it uses the scope's two-hour cap
	// instead of the runner's five-minute default.
	appActionRuntimeMaxSec = 7200
)

// init registers the two app tools with runWrite's method table.
func init() {
	writeToolMethod[apiToolAppsInstall] = http.MethodPost
	writeToolMethod[apiToolAppsLifecycle] = http.MethodPost
}

// appJobKind is the job kind one action queues.
func appJobKind(action string) string { return appJobKindPrefix + action }

// appActionOfKind is appJobKind's inverse, for a message that names the action
// already in flight. A kind outside the family cannot come back from the prefix
// lookup; if one ever does, its full kind is the honest thing to print.
func appActionOfKind(kind string) string { return strings.TrimPrefix(kind, appJobKindPrefix) }

// appActionTool maps an action word to the approval tool that authorizes it and
// reports false for a word that is not a lifecycle action. The split is by what
// the job rewrites: the install family owns the version directory, the
// lifecycle family only the unit of a row that already exists.
func appActionTool(action string) (string, bool) {
	switch action {
	case appActionInstall, appActionUpgrade, appActionUninstall:
		return apiToolAppsInstall, true
	case appActionStart, appActionStop, appActionReload:
		return apiToolAppsLifecycle, true
	default:
		return "", false
	}
}

// appActionSpec is the job's spec_json. Field order is the wire order, so the
// stored spec reads exactly as the contract writes it: {"app_id":…,"action":…}.
// The app id is the path segment, never a client-supplied body field.
type appActionSpec struct {
	AppID  string `json:"app_id"`
	Action string `json:"action"`
	// KeepData is the uninstall data choice. A pointer keeps it absent on every
	// other action and on an old client's empty body; the executor then applies
	// the safe default (keep).
	KeepData *bool `json:"keep_data,omitempty"`
}

// appActionRequest is the optional request body of one action. Confirm is the
// typed second factor of uninstall and is never persisted; keep_data is the
// data choice that is persisted in the job spec.
type appActionRequest struct {
	KeepData *bool  `json:"keep_data"`
	Confirm  string `json:"confirm"`
}

// routeAppAction owns POST /v1/apps/{id}/{action}. An unknown action word is
// 404: the endpoint does not exist, so it is not a 405 on an app path.
//
// The store gate runs before runWrite. Without a ledger there is no row to check
// the §9.3 preconditions against, and asking a human for an approval token first
// would spend a decision on a request that can only answer 503.
func (s *APIServer) routeAppAction(w http.ResponseWriter, r *http.Request, rid, id, action string) {
	tool, ok := appActionTool(action)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
		return
	}
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, rid, http.MethodPost)
		return
	}
	if !s.appStoreReady(w, rid) {
		return
	}
	s.runWrite(w, r, tool, rid, func(w http.ResponseWriter, r *http.Request, rid string) {
		s.handleAppAction(w, r, rid, id, action)
	})
}

// handleAppAction queues one lifecycle action and answers 202.
//
// The checks are ordered as the client needs them: does the app state allow
// this action (404/409), is any action for this app already in flight (409
// app_busy with the holder's job id), and only then is a row written. A busy app
// is not a version conflict: the caller retries after the current job, or asks
// for the id in details and follows it.
//
// One job per app, not per action: every appstore verb rewrites the same tree
// and the same unit, so a start queued while an install runs would race it. The
// query therefore matches the whole appstore. family on the app id.
//
// The lookup and the insert are two statements, so two requests that interleave
// between them can both queue. SQLite serialises each write but not the pair;
// closing the window needs a conditional insert (P4b-4's executor owner) or a
// unique index on jobs(kind, target) for active rows, which belongs to the
// schema, not to this handler. The executor's per-app lock (job_appstore.go)
// keeps the two rows from running at the same time; it does not stop the second
// row from existing.
func (s *APIServer) handleAppAction(w http.ResponseWriter, r *http.Request, rid, id, action string) {
	if !s.appActionTargetOK(w, r, rid, id, action) {
		return
	}
	if !s.appActionDependenciesOK(w, r, rid, id, action) {
		return
	}
	in, ok := decodeAppActionBody(w, r, rid)
	if !ok {
		return
	}
	if action == appActionUninstall && in.Confirm != id {
		reason := "required"
		if strings.TrimSpace(in.Confirm) != "" {
			reason = "mismatch"
		}
		writeConfirmError(w, rid, reason,
			`uninstalling an app must repeat its id in the body's "confirm" field`)
		return
	}
	repo, ok := s.jobsRepo(w, rid)
	if !ok {
		return
	}
	kind := appJobKind(action)
	active, busy, err := repo.ActiveForTargetPrefix(r.Context(), appJobKindPrefix, id)
	if err != nil {
		s.writeJobStoreError(w, rid, "active app job lookup", err)
		return
	}
	if busy {
		writeAPIErrorDetails(w, http.StatusConflict, "app_busy",
			fmt.Sprintf("another %s job for app %s is still active",
				appActionOfKind(active.Kind), id), rid,
			map[string]any{"job_id": active.ID})
		return
	}
	job, ok := s.queueAppAction(w, r, rid, repo, kind, id, action, in.KeepData)
	if !ok {
		return
	}
	if err := markAppstoreAction(r.Context(), s.agent, s.apps, action, id); err != nil {
		s.log.Warn("agent api: mark queued app action", "app", id, "action", action, "err", err)
	}
	auditTool, _ := appActionTool(action)
	s.emitActionAudit(r, "apps."+action, auditTool, id,
		map[string]any{"job_id": job.ID, "keep_data": keepDataValue(in.KeepData)})
	w.Header().Set("Location", apiPathJobs+"/"+job.ID)
	writeAPIJSON(w, http.StatusAccepted, agentapi.Envelope{
		OK:        true,
		Data:      agentapi.AppAction{JobID: job.ID, Status: string(job.Status)},
		RequestID: rid,
	})
}

// appActionTargetOK enforces the §9.3 existence rules. install is the one
// action that needs the app absent — a second install of a row that exists is
// 409 app_exists, not a silent reinstall of whatever version is on disk — and
// every other action needs it present, else 404 app_not_found.
func (s *APIServer) appActionTargetOK(w http.ResponseWriter, r *http.Request,
	rid, id, action string) bool {
	_, err := s.apps.Get(r.Context(), id)
	if action == appActionInstall {
		switch {
		case err == nil:
			writeAPIError(w, http.StatusConflict, "app_exists",
				"app "+id+" is already installed on this node", rid)
			return false
		case errors.Is(err, appstorerepo.ErrNotFound):
			return true
		default:
			s.writeAppStoreError(w, rid, "get app "+id, err)
			return false
		}
	}
	if err != nil {
		if errors.Is(err, appstorerepo.ErrNotFound) {
			writeAPIError(w, http.StatusNotFound, "app_not_found",
				"no app with that id is installed on this node", rid)
		} else {
			s.writeAppStoreError(w, rid, "get app "+id, err)
		}
		return false
	}
	return true
}

// queueAppAction writes the job row. A failure is 500 with the driver's detail
// only in the agent log; the client gets the stable internal code, because the
// message may name the database file.
func (s *APIServer) queueAppAction(w http.ResponseWriter, r *http.Request, rid string,
	repo *jobrepo.Repo, kind, id, action string, keepData *bool) (jobrepo.Job, bool) {
	spec, err := json.Marshal(appActionSpec{AppID: id, Action: action, KeepData: keepData})
	if err != nil {
		s.log.Error("agent api: encode app action spec", "app", id, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot queue the app action", rid)
		return jobrepo.Job{}, false
	}
	job, err := repo.Create(r.Context(), jobrepo.Job{
		ID:         "job_" + randomID(),
		Kind:       kind,
		Target:     id,
		Priority:   appActionPriority,
		RuntimeMax: appActionRuntimeMaxSec,
		SpecJSON:   string(spec),
	})
	if err != nil {
		s.log.Error("agent api: queue the app action", "app", id,
			"action", action, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot queue the app action", rid)
		return jobrepo.Job{}, false
	}
	return job, true
}

// decodeAppActionBody reads the optional action body. An absent/empty body is
// the old client's shape and decodes as the zero value; anything larger than the
// shared small-write bound is refused before it is parsed.
func decodeAppActionBody(w http.ResponseWriter, r *http.Request, rid string) (appActionRequest, bool) {
	var in appActionRequest
	if r.Body == nil {
		return in, true
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, fileJSONBodyMaxBytes))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request",
			"cannot read the app action body", rid)
		return in, false
	}
	if strings.TrimSpace(string(body)) == "" {
		return in, true
	}
	if err := json.Unmarshal(body, &in); err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid,
			"the app action body is not a JSON object", rid)
		return in, false
	}
	return in, true
}

// keepDataValue is the audit detail: an omitted choice is recorded as the safe
// default the executor will apply.
func keepDataValue(v *bool) bool {
	return v == nil || *v
}
