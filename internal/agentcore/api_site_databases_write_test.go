package agentcore

// P4d-6 tests for the write half of the site-database binding surface:
// POST /v1/sites/{id}/databases (sites.database, risk=write) and
// DELETE /v1/sites/{id}/databases/{database_id} (sites.database.delete,
// risk=destructive, confirm=database_id). Every call carries a real approval
// token from the fixture key, so the tool, risk and confirm gates are the ones
// a panel would meet.

import (
	"context"
	"net/http"
	"testing"

	"saopanel/pkg/agentapi"
	"saopanel/pkg/approvaltoken"
)

func TestAPISiteDatabaseBindEndpoint(t *testing.T) {
	fx := newSiteDatabaseFixture(t)
	body := jsonBytes(t, agentapi.SiteDatabaseBind{
		DatabaseID: "app", ServerID: "pg-main", Purpose: "site data",
	})

	rec := fx.call(t, apiToolSitesDatabase, http.MethodPost, siteDatabasePath, body, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("bind = %d (%s)", rec.Code, rec.Body)
	}
	got := dataAs[agentapi.SiteDatabase](t, envelopeOf(t, rec))
	if got.SiteID != "blog" || got.DatabaseID != "app" || got.ServerID != "pg-main" ||
		got.Purpose != "site data" || got.CreatedAt.IsZero() {
		t.Fatalf("bound = %+v", got)
	}
	if loc := rec.Header().Get("Location"); loc != siteDatabaseItem {
		t.Fatalf("Location = %q, want %q", loc, siteDatabaseItem)
	}

	rows, err := fx.siteRepo.ListSiteDatabases(context.Background(), "blog")
	if err != nil || len(rows) != 1 || rows[0].DatabaseID != "app" {
		t.Fatalf("stored bindings = %+v, %v", rows, err)
	}

	rec = fx.call(t, apiToolSitesDatabase, http.MethodPost, siteDatabasePath, body, nil)
	wantAPIError(t, rec, http.StatusConflict, codeAlreadyExists)

	ghost := jsonBytes(t, agentapi.SiteDatabaseBind{DatabaseID: "ghost", ServerID: "pg-main"})
	rec = fx.call(t, apiToolSitesDatabase, http.MethodPost, siteDatabasePath, ghost, nil)
	wantAPIError(t, rec, http.StatusNotFound, codeDatabaseNotFound)

	rec = fx.call(t, apiToolSitesDatabase, http.MethodPost,
		apiPathSites+"/ghost/"+siteRouteDatabases, body, nil)
	wantAPIError(t, rec, http.StatusNotFound, "site_not_found")

	rec = fx.call(t, apiToolSitesDatabase, http.MethodPost, siteDatabasePath,
		jsonBytes(t, agentapi.SiteDatabaseBind{ServerID: "pg-main"}), nil)
	errObj := wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
	if errObj.Details["field"] != "database_id" {
		t.Fatalf("missing database_id details = %+v", errObj.Details)
	}
	rec = fx.call(t, apiToolSitesDatabase, http.MethodPost, siteDatabasePath,
		jsonBytes(t, agentapi.SiteDatabaseBind{DatabaseID: "analytics"}), nil)
	errObj = wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
	if errObj.Details["field"] != "server_id" {
		t.Fatalf("missing server_id details = %+v", errObj.Details)
	}
}

func TestAPISiteDatabaseUnbindEndpoint(t *testing.T) {
	fx := newSiteDatabaseFixture(t)
	fx.bind(t, "blog", "app", "site data")
	target := siteDatabaseItem + "?confirm=app"

	rec := fx.call(t, apiToolSitesDatabaseDelete, http.MethodDelete, target, nil, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("unbind = %d (%s)", rec.Code, rec.Body)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("unbind body = %q, want empty", rec.Body)
	}
	rows, err := fx.siteRepo.ListSiteDatabases(context.Background(), "blog")
	if err != nil || len(rows) != 0 {
		t.Fatalf("after unbind = %+v, %v, want empty", rows, err)
	}

	rec = fx.call(t, apiToolSitesDatabaseDelete, http.MethodDelete, target, nil, nil)
	wantAPIError(t, rec, http.StatusNotFound, codeSiteDatabaseNotFound)

	ghost := apiPathSites + "/ghost/" + siteRouteDatabases + "/app?confirm=app"
	rec = fx.call(t, apiToolSitesDatabaseDelete, http.MethodDelete, ghost, nil, nil)
	wantAPIError(t, rec, http.StatusNotFound, "site_not_found")
}

func TestAPISiteDatabaseUnbindConfirm(t *testing.T) {
	fx := newSiteDatabaseFixture(t)
	rec := fx.call(t, apiToolSitesDatabaseDelete, http.MethodDelete, siteDatabaseItem, nil, nil)
	errObj := wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
	if errObj.Details["reason"] != "confirm_required" {
		t.Fatalf("no confirm details = %+v", errObj.Details)
	}

	mismatch := siteDatabaseItem + "?confirm=analytics"
	rec = fx.call(t, apiToolSitesDatabaseDelete, http.MethodDelete, mismatch, nil, nil)
	errObj = wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
	if errObj.Details["reason"] != "confirm_mismatch" {
		t.Fatalf("mismatch details = %+v", errObj.Details)
	}
}

func TestAPISiteDatabaseUnbindApproval(t *testing.T) {
	fx := newSiteDatabaseFixture(t)
	target := siteDatabaseItem + "?confirm=app"

	// A token minted for risk=write cannot authorise a destructive unbind.
	writeRisk := fx.mint(t, apiToolSitesDatabaseDelete, http.MethodDelete, target, nil,
		func(c *approvaltoken.Claims) { c.Risk = apiApprovalRiskWrite })
	rec := apiWriteBody(t, fx.s, http.MethodDelete, target, apiTestToken, nil,
		map[string]string{apiApprovalHeader: writeRisk})
	wantAPIError(t, rec, http.StatusForbidden, codeApprovalRiskMismatch)

	// The bind tool cannot authorise the unbind route.
	wrongTool := fx.approve(t, apiToolSitesDatabase, http.MethodDelete, target, nil)
	rec = apiWriteBody(t, fx.s, http.MethodDelete, target, apiTestToken, nil,
		map[string]string{apiApprovalHeader: wrongTool})
	wantAPIError(t, rec, http.StatusForbidden, codeApprovalToolMismatch)
}

func TestAPISiteDatabaseBindRiskMismatch(t *testing.T) {
	fx := newSiteDatabaseFixture(t)
	body := jsonBytes(t, agentapi.SiteDatabaseBind{DatabaseID: "app", ServerID: "pg-main"})
	destructive := fx.mint(t, apiToolSitesDatabase, http.MethodPost, siteDatabasePath, body,
		func(c *approvaltoken.Claims) { c.Risk = apiApprovalRiskDestructive })
	rec := apiWriteBody(t, fx.s, http.MethodPost, siteDatabasePath, apiTestToken, body,
		map[string]string{apiApprovalHeader: destructive})
	wantAPIError(t, rec, http.StatusForbidden, codeApprovalRiskMismatch)
}
