package agentcore

// P4b-2 tests for the read-only app surface (GET /v1/apps, GET /v1/apps/{id}).
// Every test runs against a real node database created by store.OpenNode and
// real rows written through appstorerepo, because the endpoints are readers
// over that ledger: a fake repo would pin the handlers but not the schema they
// depend on.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/appstorerepo"
	"saopanel/internal/core/store"
	"saopanel/pkg/agentapi"
)

// appsFixture is a server whose only wired input is a real agent database.
type appsFixture struct {
	s     *APIServer
	repo  *appstorerepo.Repo
	clock *apiTestClock
}

func newAppsFixture(t *testing.T) *appsFixture {
	t.Helper()
	db, err := store.OpenNode(context.Background(), filepath.Join(t.TempDir(), "state", "node.db"))
	if err != nil {
		t.Fatalf("node db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s, clock := newTestAPIServer(t, APIOptions{DB: db})
	return &appsFixture{s: s, repo: appstorerepo.New(db.SQL(), "n_test", clock.Now), clock: clock}
}

// add writes one ledger row one clock minute after the previous one, so the
// list's updated_at ordering is deterministic.
func (fx *appsFixture) add(t *testing.T, rec appstorerepo.Record) appstorerepo.Record {
	t.Helper()
	fx.clock.at = fx.clock.at.Add(time.Minute)
	out, err := fx.repo.Put(context.Background(), rec)
	if err != nil {
		t.Fatalf("put app %s: %v", rec.ID, err)
	}
	return out
}

// seed inserts beta first and alpha second so a list that accidentally keeps
// insertion order or updated_at order cannot pass; the repository's id order is
// the only correct answer.
func (fx *appsFixture) seed(t *testing.T) map[string]appstorerepo.Record {
	t.Helper()
	rows := make(map[string]appstorerepo.Record, 2)
	beta := fx.add(t, appstorerepo.Record{
		ID: "beta", Version: "0.9.0", Build: "b0",
		VersionDir: "/opt/saopanel/apps/beta/0.9.0",
		State:      appstorerepo.Stopped,
		Unit:       "saopanel-beta.service",
		// A row whose manifest declared nothing: the wire field must be [].
		Capabilities: []string{},
	})
	rows[beta.ID] = beta
	alpha := fx.add(t, appstorerepo.Record{
		ID: "alpha", Version: "1.27.0", Build: "b20261201",
		VersionDir:   "/opt/saopanel/apps/alpha/1.27.0",
		State:        appstorerepo.Running,
		Unit:         "saopanel-alpha.service",
		Capabilities: []string{"config", "reload", "service"},
		Message:      "active since boot",
	})
	rows[alpha.ID] = alpha
	return rows
}

// do sends one authenticated GET-style request, with optional extra headers.
func (fx *appsFixture) do(t *testing.T, method, path string, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	return rec
}

// wantAppFromRecord is the whole DTO expected from one ledger row, so a field
// that maps to the wrong column (version vs app_version especially) fails.
func wantAppFromRecord(rec appstorerepo.Record) agentapi.App {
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

func TestAPIAppsList(t *testing.T) {
	fx := newAppsFixture(t)
	rows := fx.seed(t)

	rec := fx.do(t, http.MethodGet, apiPathApps, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	list := dataAs[agentapi.AppList](t, envelopeOf(t, rec))
	if len(list.Items) != 2 {
		t.Fatalf("items = %+v, want alpha and beta", list.Items)
	}
	if ids := []string{list.Items[0].ID, list.Items[1].ID}; !slices.Equal(ids, []string{"alpha", "beta"}) {
		t.Fatalf("order = %v, want alpha,beta", ids)
	}
	if list.HasMore {
		t.Fatal("has_more = true, but the ledger is read whole")
	}
	if got, want := list.Items[0], wantAppFromRecord(rows["alpha"]); !reflect.DeepEqual(got, want) {
		t.Fatalf("alpha = %+v, want %+v", got, want)
	}
	if got, want := list.Items[1], wantAppFromRecord(rows["beta"]); !reflect.DeepEqual(got, want) {
		t.Fatalf("beta = %+v, want %+v", got, want)
	}
	if list.Items[1].Capabilities == nil {
		t.Fatal("capabilities must be an array, not null")
	}
}

func TestAPIAppListEmptyItemsAreArray(t *testing.T) {
	fx := newAppsFixture(t)
	rec := fx.do(t, http.MethodGet, apiPathApps, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	list := dataAs[agentapi.AppList](t, envelopeOf(t, rec))
	if list.Items == nil || len(list.Items) != 0 {
		t.Fatalf("items = %v, want an empty array", list.Items)
	}
	if !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("empty list encoded as null: %s", rec.Body)
	}
}

func TestAPIAppGet(t *testing.T) {
	fx := newAppsFixture(t)
	rows := fx.seed(t)
	want := wantAppFromRecord(rows["alpha"])

	rec := fx.do(t, http.MethodGet, apiPathApps+"/alpha", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("ETag"); got != want.ETag {
		t.Fatalf("ETag header = %q, want %q", got, want.ETag)
	}
	app := dataAs[agentapi.App](t, envelopeOf(t, rec))
	if !reflect.DeepEqual(app, want) {
		t.Fatalf("app = %+v, want %+v", app, want)
	}
	// The two version numbers must not be swapped: app_version is the
	// application version column, version/etag carry resource_version.
	if app.AppVersion != "1.27.0" || app.Version != rows["alpha"].ResourceVersion {
		t.Fatalf("version mapping = app_version %q, version %d", app.AppVersion, app.Version)
	}
	if app.VersionDir != "/opt/saopanel/apps/alpha/1.27.0" || app.Unit != "saopanel-alpha.service" {
		t.Fatalf("build metadata = %+v", app)
	}
}

func TestAPIAppGetNotFound(t *testing.T) {
	fx := newAppsFixture(t)
	fx.seed(t)
	rec := fx.do(t, http.MethodGet, apiPathApps+"/ghost", nil)
	wantAPIError(t, rec, http.StatusNotFound, "app_not_found")
}

func TestAPIAppGetNotModified(t *testing.T) {
	fx := newAppsFixture(t)
	rows := fx.seed(t)
	etag := rows["alpha"].ETag()
	for _, inm := range []string{etag, "W/" + etag, `"other", ` + etag, "*"} {
		t.Run(inm, func(t *testing.T) {
			rec := fx.do(t, http.MethodGet, apiPathApps+"/alpha",
				map[string]string{"If-None-Match": inm})
			if rec.Code != http.StatusNotModified {
				t.Fatalf("status = %d, want 304 (%s)", rec.Code, rec.Body)
			}
			if rec.Body.Len() != 0 {
				t.Fatalf("304 wrote a body: %q", rec.Body)
			}
			if got := rec.Header().Get("ETag"); got != etag {
				t.Fatalf("304 ETag = %q, want %q", got, etag)
			}
		})
	}
}

func TestAPIAppsUnavailable(t *testing.T) {
	// No node database: there is no ledger to read, and an empty list would
	// claim "no apps installed" instead of "the store is missing".
	s, _ := newTestAPIServer(t, APIOptions{})
	if s.apps != nil {
		t.Fatal("apps repo built without a node database")
	}
	for _, path := range []string{apiPathApps, apiPathApps + "/nginx"} {
		rec := apiDo(t, s, http.MethodGet, path, apiTestToken, "req_apps_503")
		wantAPIError(t, rec, http.StatusServiceUnavailable, "apps_unavailable")
	}
}

func TestAPIAppsMethodNotAllowed(t *testing.T) {
	fx := newAppsFixture(t)
	fx.seed(t)
	for _, path := range []string{apiPathApps, apiPathApps + "/alpha"} {
		rec := fx.do(t, http.MethodPost, path, nil)
		wantAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
		if got := rec.Header().Get("Allow"); got != http.MethodGet {
			t.Fatalf("%s Allow = %q, want GET", path, got)
		}
	}
}

func TestAPIAppsAuthRequired(t *testing.T) {
	fx := newAppsFixture(t)
	rec := apiDo(t, fx.s, http.MethodGet, apiPathApps, "", "req_apps_auth")
	wantAPIError(t, rec, http.StatusUnauthorized, "unauthenticated")
}

// A deeper path and a trailing slash are this surface's 404, not an app id and
// not a fall-through to the file router. {id}/{action} is not deeper any more:
// the six lifecycle words are routes now (api_apps_write.go), so they answer
// 405 to GET instead.
func TestAPIAppsUnknownPath(t *testing.T) {
	fx := newAppsFixture(t)
	fx.seed(t)
	for _, path := range []string{apiPathApps + "/", apiPathApps + "/alpha/install/x", apiPathApps + "//"} {
		rec := fx.do(t, http.MethodGet, path, nil)
		wantAPIError(t, rec, http.StatusNotFound, "not_found")
	}
}
