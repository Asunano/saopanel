package agentcore

// P4d-6 tests for the site-database binding surface: the shared fixture, the
// read path and the error paths (method, auth, unknown path, missing store).
// Every test runs against a real node database and, where a write is involved,
// the real approval gate (newApprovalFixture). The writes live in
// api_site_databases_write_test.go so each file stays inside the line budget.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/databaserepo"
	"saopanel/internal/core/siterepo"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/approvaltoken"
)

const (
	siteDatabasePath = apiPathSites + "/blog/" + siteRouteDatabases
	siteDatabaseItem = siteDatabasePath + "/app"
)

// siteDatabaseFixture is the approval fixture plus the two stores the surface
// reads: site rows and database rows. A binding is a link between them, so both
// are seeded through their repositories rather than through raw SQL.
type siteDatabaseFixture struct {
	*approvalFixture
	siteRepo *siterepo.Repo
}

func newSiteDatabaseFixture(t *testing.T) *siteDatabaseFixture {
	t.Helper()
	fx := &siteDatabaseFixture{approvalFixture: newApprovalFixture(t)}
	fx.siteRepo = siterepo.New(fx.db.SQL(), approvalTestNode, fx.clock.Now)
	for _, id := range []string{"blog", "shop"} {
		fx.clock.at = fx.clock.at.Add(time.Minute)
		if _, err := fx.siteRepo.CreateSite(context.Background(), siterepo.Site{
			ID: id, Name: strings.ToUpper(id), Root: fx.root + "/www/" + id,
		}); err != nil {
			t.Fatalf("seed site %s: %v", id, err)
		}
	}
	fx.clock.at = fx.clock.at.Add(time.Minute)
	if _, err := fx.s.dbrepo.CreateServer(context.Background(), databaserepo.Server{
		ID: "pg-main", Engine: databaserepo.EnginePostgreSQL, Name: "Postgres",
		Listen: "127.0.0.1:5432", ManagementMode: databaserepo.ManagementAdopted,
		Version: "16.2",
	}); err != nil {
		t.Fatalf("seed database server: %v", err)
	}
	for _, db := range []databaserepo.Database{
		{ID: "app", ServerID: "pg-main", Name: "app", Charset: "utf8mb4", Purpose: "site data"},
		{ID: "analytics", ServerID: "pg-main", Name: "analytics", Charset: "utf8mb4"},
	} {
		fx.clock.at = fx.clock.at.Add(time.Minute)
		if _, err := fx.s.dbrepo.CreateDatabase(context.Background(), db); err != nil {
			t.Fatalf("seed database %s: %v", db.ID, err)
		}
	}
	return fx
}

// bind seeds one binding without an HTTP call, for tests whose subject is the
// read or the delete path.
func (fx *siteDatabaseFixture) bind(t *testing.T, siteID, databaseID, purpose string) siterepo.SiteDatabase {
	t.Helper()
	fx.clock.at = fx.clock.at.Add(time.Minute)
	if err := fx.siteRepo.BindSiteDatabase(context.Background(), siteID, databaseID, "pg-main", purpose); err != nil {
		t.Fatalf("seed binding %s/%s: %v", siteID, databaseID, err)
	}
	row, err := fx.siteRepo.GetSiteDatabase(context.Background(), siteID, databaseID)
	if err != nil {
		t.Fatalf("read binding %s/%s: %v", siteID, databaseID, err)
	}
	return row
}

// approve mints a token whose risk is the tool's real class, so a test never
// restates the risk table it is checking.
func (fx *siteDatabaseFixture) approve(t *testing.T, tool, method, target string, body []byte) string {
	t.Helper()
	return fx.mint(t, tool, method, target, body, func(c *approvaltoken.Claims) {
		c.Risk = toolRisk(tool)
	})
}

// call sends one request with a fresh approval token and optional extra headers.
func (fx *siteDatabaseFixture) call(t *testing.T, tool, method, target string, body []byte,
	hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	headers := map[string]string{apiApprovalHeader: fx.approve(t, tool, method, target, body)}
	for k, v := range hdr {
		headers[k] = v
	}
	return apiWriteBody(t, fx.s, method, target, apiTestToken, body, headers)
}

// do sends one authenticated request without an approval token.
func (fx *siteDatabaseFixture) do(t *testing.T, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	return fx.approvalFixture.do(t, method, target, nil, "")
}

func TestAPISiteDatabasesList(t *testing.T) {
	fx := newSiteDatabaseFixture(t)

	rec := fx.do(t, http.MethodGet, siteDatabasePath)
	if rec.Code != http.StatusOK {
		t.Fatalf("empty list = %d (%s)", rec.Code, rec.Body)
	}
	list := dataAs[agentapi.SiteDatabaseList](t, envelopeOf(t, rec))
	if len(list.Items) != 0 || list.Items == nil {
		t.Fatalf("empty list = %+v, want []", list.Items)
	}

	fx.bind(t, "blog", "app", "site data")
	fx.bind(t, "blog", "analytics", "")

	rec = fx.do(t, http.MethodGet, siteDatabasePath)
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d (%s)", rec.Code, rec.Body)
	}
	list = dataAs[agentapi.SiteDatabaseList](t, envelopeOf(t, rec))
	// The order is database_id ascending: analytics before app.
	if len(list.Items) != 2 || list.Items[0].DatabaseID != "analytics" || list.Items[1].DatabaseID != "app" {
		t.Fatalf("list = %+v, want analytics then app", list.Items)
	}
	if list.Items[1].SiteID != "blog" || list.Items[1].ServerID != "pg-main" ||
		list.Items[1].Purpose != "site data" {
		t.Fatalf("app binding = %+v", list.Items[1])
	}

	// The binding list is scoped by site: the other site has none.
	rec = fx.do(t, http.MethodGet, apiPathSites+"/shop/"+siteRouteDatabases)
	if rec.Code != http.StatusOK {
		t.Fatalf("shop list = %d (%s)", rec.Code, rec.Body)
	}
	other := dataAs[agentapi.SiteDatabaseList](t, envelopeOf(t, rec))
	if len(other.Items) != 0 {
		t.Fatalf("shop bindings = %+v, want none", other.Items)
	}

	rec = fx.do(t, http.MethodGet, apiPathSites+"/ghost/"+siteRouteDatabases)
	wantAPIError(t, rec, http.StatusNotFound, "site_not_found")
}

func TestAPISiteDatabasesMethodNotAllowed(t *testing.T) {
	fx := newSiteDatabaseFixture(t)
	fx.bind(t, "blog", "app", "")

	cases := []struct {
		method, path, allow string
	}{
		{http.MethodPut, siteDatabasePath, "GET, HEAD, POST"},
		{http.MethodDelete, siteDatabasePath, "GET, HEAD, POST"},
		{http.MethodGet, siteDatabaseItem, "DELETE"},
		{http.MethodPost, siteDatabaseItem, "DELETE"},
		{http.MethodPut, siteDatabaseItem, "DELETE"},
	}
	for _, tc := range cases {
		rec := fx.do(t, tc.method, tc.path)
		wantAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
		if got := rec.Header().Get("Allow"); got != tc.allow {
			t.Fatalf("%s %s Allow = %q, want %q", tc.method, tc.path, got, tc.allow)
		}
	}
}

func TestAPISiteDatabasesUnknownPath(t *testing.T) {
	fx := newSiteDatabaseFixture(t)
	for _, path := range []string{
		siteDatabasePath + "/",
		siteDatabasePath + "/app/extra",
		apiPathSites + "/blog/database",
		apiPathSites + "/blog/databases/app/",
	} {
		rec := fx.do(t, http.MethodGet, path)
		wantAPIError(t, rec, http.StatusNotFound, "not_found")
	}
}

func TestAPISiteDatabasesUnauthorized(t *testing.T) {
	fx := newSiteDatabaseFixture(t)
	fx.bind(t, "blog", "app", "")

	req := httptest.NewRequest(http.MethodGet, siteDatabasePath, nil)
	rec := httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	wantAPIError(t, rec, http.StatusUnauthorized, "unauthenticated")

	rec = apiDo(t, fx.s, http.MethodGet, siteDatabasePath, "wrong-token", "req_site_db_unauth")
	wantAPIError(t, rec, http.StatusUnauthorized, "token_invalid")
}

func TestAPISiteDatabasesUnavailable(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, siteDatabasePath},
		{http.MethodPost, siteDatabasePath},
		{http.MethodDelete, siteDatabaseItem + "?confirm=app"},
	} {
		rec := apiDo(t, s, tc.method, tc.path, apiTestToken, "req_site_db_unavailable")
		wantAPIError(t, rec, http.StatusServiceUnavailable, "sites_unavailable")
	}
	// The method gate runs before the store gate: a PUT on a known path is 405.
	rec := apiDo(t, s, http.MethodPut, siteDatabasePath, apiTestToken, "req_site_db_unavailable")
	wantAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
}

func TestAPISiteDatabasesRequireApproval(t *testing.T) {
	fx := newSiteDatabaseFixture(t)
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, siteDatabasePath},
		{http.MethodDelete, siteDatabaseItem + "?confirm=app"},
	} {
		rec := fx.do(t, tc.method, tc.path)
		wantAPIError(t, rec, http.StatusForbidden, codeApprovalRequired)
	}
}
