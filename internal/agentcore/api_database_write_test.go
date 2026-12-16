package agentcore

// P4d-3 tests for the database write surface. Every test runs against a real
// node database and the real approval gate (newApprovalFixture): the routes are
// verified for the status, the ETag and the row they leave behind, not for a
// mock call count.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/databaserepo"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/approvaltoken"
)

type databaseWriteFixture struct {
	*approvalFixture
	repo *databaserepo.Repo
}

func newDatabaseWriteFixture(t *testing.T) *databaseWriteFixture {
	t.Helper()
	fx := newApprovalFixture(t)
	return &databaseWriteFixture{approvalFixture: fx, repo: fx.s.dbrepo}
}

// addServer seeds one server with a registered admin secret, so a test can see
// that a rename preserves it. The clock steps a minute per row.
func (fx *databaseWriteFixture) addServer(t *testing.T, id string) databaserepo.Server {
	t.Helper()
	fx.clock.at = fx.clock.at.Add(time.Minute)
	row, err := fx.repo.CreateServer(context.Background(), databaserepo.Server{
		ID: id, Engine: databaserepo.EnginePostgreSQL, Name: "Postgres " + id,
		Listen: "127.0.0.1:5432", ManagementMode: databaserepo.ManagementAdopted,
		Version:   "16.2",
		SecretRef: filepath.Join(fx.root, "state", "secrets", "databases", id+".dsn"),
	})
	if err != nil {
		t.Fatalf("seed server %s: %v", id, err)
	}
	return row
}

func (fx *databaseWriteFixture) addDatabase(t *testing.T, id, serverID string) databaserepo.Database {
	t.Helper()
	fx.clock.at = fx.clock.at.Add(time.Minute)
	row, err := fx.repo.CreateDatabase(context.Background(), databaserepo.Database{
		ID: id, ServerID: serverID, Name: id, Charset: "utf8mb4", Purpose: "site data",
	})
	if err != nil {
		t.Fatalf("seed database %s: %v", id, err)
	}
	return row
}

func (fx *databaseWriteFixture) addBackup(t *testing.T, id, databaseID string) databaserepo.Backup {
	t.Helper()
	fx.clock.at = fx.clock.at.Add(time.Minute)
	row, err := fx.repo.CreateBackup(context.Background(), databaserepo.Backup{
		ID: id, DatabaseID: databaseID, Name: id,
		Path:  filepath.Join(fx.root, "state", "backups", "databases", databaseID, id+".sql.gz"),
		State: databaserepo.BackupReady,
	})
	if err != nil {
		t.Fatalf("seed backup %s: %v", id, err)
	}
	return row
}

// approve mints a token whose risk is the tool's real class, so a test never
// restates the table it is checking.
func (fx *databaseWriteFixture) approve(t *testing.T, tool, method, target string, body []byte) string {
	t.Helper()
	return fx.mint(t, tool, method, target, body, func(c *approvaltoken.Claims) {
		c.Risk = toolRisk(tool)
	})
}

// call sends one request with a fresh approval token and optional extra headers
// (If-Match). The target includes the query, because the token binds the URI.
func (fx *databaseWriteFixture) call(t *testing.T, tool, method, target string, body []byte,
	hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	headers := map[string]string{apiApprovalHeader: fx.approve(t, tool, method, target, body)}
	for k, v := range hdr {
		headers[k] = v
	}
	return apiWriteBody(t, fx.s, method, target, apiTestToken, body, headers)
}

// databaseServerBody is one valid server definition; id empty means "mint one".
func databaseServerBody(id string) agentapi.DatabaseServer {
	return agentapi.DatabaseServer{
		ID: id, Engine: "postgresql", Name: "Postgres", Listen: "127.0.0.1:5432",
		ManagementMode: "adopted", Version: "16.2",
	}
}

func databaseSchemaBody(id, serverID, name string) agentapi.Database {
	return agentapi.Database{ID: id, ServerID: serverID, Name: name,
		Charset: "utf8mb4", Purpose: "site data"}
}

func TestAPIDatabaseServerCreateEndpoint(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	fx.clock.at = fx.clock.at.Add(time.Minute)

	rec := fx.call(t, apiToolDatabaseWrite, http.MethodPost, apiPathDatabaseServers,
		jsonBytes(t, databaseServerBody("")), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d (%s)", rec.Code, rec.Body)
	}
	got := dataAs[agentapi.DatabaseServer](t, envelopeOf(t, rec))
	if got.ResourceVersion != 1 || got.HasSecret || got.Engine != "postgresql" ||
		got.ManagementMode != "adopted" || got.CreatedAt != fx.clock.at {
		t.Fatalf("created server = %+v", got)
	}
	etag := rec.Header().Get("ETag")
	if !strings.HasPrefix(etag, `"db:db_`) || !strings.HasSuffix(etag, `:1"`) {
		t.Fatalf("ETag = %q", etag)
	}
	if loc := rec.Header().Get("Location"); loc != apiPathDatabaseServers+"/"+got.ID {
		t.Fatalf("Location = %q", loc)
	}
	for _, forbidden := range []string{"secret_ref", "password", "dsn"} {
		if strings.Contains(rec.Body.String(), forbidden) {
			t.Fatalf("create leaked %q: %s", forbidden, rec.Body)
		}
	}

	rec = fx.call(t, apiToolDatabaseWrite, http.MethodPost, apiPathDatabaseServers,
		jsonBytes(t, databaseServerBody("pg-main")), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create pg-main = %d (%s)", rec.Code, rec.Body)
	}
	if etag := rec.Header().Get("ETag"); etag != `"db:pg-main:1"` {
		t.Fatalf("explicit-id ETag = %q", etag)
	}

	// A second registration of the same id is a conflict, never an upsert.
	rec = fx.call(t, apiToolDatabaseWrite, http.MethodPost, apiPathDatabaseServers,
		jsonBytes(t, databaseServerBody("pg-main")), nil)
	wantAPIError(t, rec, http.StatusConflict, codeAlreadyExists)

	for _, bad := range []agentapi.DatabaseServer{
		{ID: "mysql", Engine: "mysql", Name: "x", ManagementMode: "managed"},
		{ID: "noname", Engine: "postgresql", ManagementMode: "managed"},
		{ID: "nomode", Engine: "postgresql", Name: "x", ManagementMode: "owned"},
		{ID: "bad id", Engine: "postgresql", Name: "x", ManagementMode: "managed"},
	} {
		rec = fx.call(t, apiToolDatabaseWrite, http.MethodPost, apiPathDatabaseServers,
			jsonBytes(t, bad), nil)
		wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
	}
}

func TestAPIDatabaseServerUpdateEndpoint(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	fx.addServer(t, "pg-main")
	path := apiPathDatabaseServers + "/pg-main"
	body := func() []byte {
		in := databaseServerBody("pg-main")
		in.Name, in.Version = "Renamed", "16.3"
		return jsonBytes(t, in)
	}

	rec := fx.call(t, apiToolDatabaseWrite, http.MethodPut, path, body(), nil)
	wantAPIError(t, rec, http.StatusPreconditionRequired, codePreconditionRequired)

	rec = fx.call(t, apiToolDatabaseWrite, http.MethodPut, path, body(),
		map[string]string{"If-Match": `"db:pg-main:2"`})
	wantAPIError(t, rec, http.StatusConflict, codeVersionConflict)
	if row, err := fx.repo.GetServer(context.Background(), "pg-main"); err != nil || row.Name == "Renamed" {
		t.Fatalf("a stale PUT changed the row: %+v, %v", row, err)
	}

	assertDatabaseUpdateRejects(t, fx, path, body())

	rec = fx.call(t, apiToolDatabaseWrite, http.MethodPut, path, body(),
		map[string]string{"If-Match": `"db:pg-main:1"`})
	if rec.Code != http.StatusOK {
		t.Fatalf("conditional PUT = %d (%s)", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("ETag"); got != `"db:pg-main:2"` {
		t.Fatalf("updated ETag = %q", got)
	}
	got := dataAs[agentapi.DatabaseServer](t, envelopeOf(t, rec))
	if got.ResourceVersion != 2 || got.Name != "Renamed" || got.Version != "16.3" {
		t.Fatalf("updated server = %+v", got)
	}
	// secret_ref is not on the wire, so the update must keep the stored file.
	if !got.HasSecret {
		t.Fatal("an update cleared the registered secret")
	}

	// The version the client just replaced is stale now.
	rec = fx.call(t, apiToolDatabaseWrite, http.MethodPut, path, body(),
		map[string]string{"If-Match": `"db:pg-main:1"`})
	wantAPIError(t, rec, http.StatusConflict, codeVersionConflict)
}

func TestAPIDatabaseServerDeleteEndpoint(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	fx.addServer(t, "gone")
	path := apiPathDatabaseServers + "/gone?confirm=gone"

	rec := fx.call(t, apiToolDatabaseDelete, http.MethodDelete, path, nil, nil)
	wantAPIError(t, rec, http.StatusPreconditionRequired, codePreconditionRequired)

	rec = fx.call(t, apiToolDatabaseDelete, http.MethodDelete, path, nil,
		map[string]string{"If-Match": `"db:gone:7"`})
	wantAPIError(t, rec, http.StatusConflict, codeVersionConflict)

	writeRisk := fx.mint(t, apiToolDatabaseDelete, http.MethodDelete, path, nil, nil)
	wantAPIError(t, fx.do(t, http.MethodDelete, path, nil, writeRisk),
		http.StatusForbidden, codeApprovalRiskMismatch)

	// A missing confirm is a malformed call: 422, and the token is not spent.
	noConfirm := apiPathDatabaseServers + "/gone"
	token := fx.approve(t, apiToolDatabaseDelete, http.MethodDelete, noConfirm, nil)
	wantAPIError(t, fx.do(t, http.MethodDelete, noConfirm, nil, token),
		http.StatusUnprocessableEntity, codeArgsInvalid)
	mismatch := apiPathDatabaseServers + "/gone?confirm=other"
	token = fx.approve(t, apiToolDatabaseDelete, http.MethodDelete, mismatch, nil)
	wantAPIError(t, fx.do(t, http.MethodDelete, mismatch, nil, token),
		http.StatusUnprocessableEntity, codeArgsInvalid)

	rec = fx.call(t, apiToolDatabaseDelete, http.MethodDelete, path, nil,
		map[string]string{"If-Match": `"db:gone:1"`})
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("delete = %d, body %q", rec.Code, rec.Body)
	}
	wantAPIError(t, fx.do(t, http.MethodGet, apiPathDatabaseServers+"/gone", nil, ""),
		http.StatusNotFound, codeDatabaseServerNotFound)
	rec = fx.call(t, apiToolDatabaseDelete, http.MethodDelete, path, nil,
		map[string]string{"If-Match": `"db:gone:1"`})
	wantAPIError(t, rec, http.StatusNotFound, codeDatabaseServerNotFound)
}

func TestAPIDatabaseSchemaCreateEndpoint(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	fx.addServer(t, "pg-main")
	path := apiPathDatabaseServers + "/pg-main/databases"

	rec := fx.call(t, apiToolDatabaseWrite, http.MethodPost, path,
		jsonBytes(t, databaseSchemaBody("", "", "app")), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create schema = %d (%s)", rec.Code, rec.Body)
	}
	got := dataAs[agentapi.Database](t, envelopeOf(t, rec))
	if got.ID != "pg-main:app" || got.ServerID != "pg-main" || got.ResourceVersion != 1 ||
		got.ETag != `"dbserver:pg-main:app:1"` {
		t.Fatalf("created schema = %+v", got)
	}
	if loc := rec.Header().Get("Location"); loc != apiPathDatabaseDatabases+"/pg-main:app" {
		t.Fatalf("Location = %q", loc)
	}
	if etag := rec.Header().Get("ETag"); etag != got.ETag {
		t.Fatalf("ETag header = %q, body = %q", etag, got.ETag)
	}

	rec = fx.call(t, apiToolDatabaseWrite, http.MethodPost, path,
		jsonBytes(t, databaseSchemaBody("analytics", "pg-main", "analytics")), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("explicit schema id = %d (%s)", rec.Code, rec.Body)
	}

	// The name is unique per server even when the ids differ.
	rec = fx.call(t, apiToolDatabaseWrite, http.MethodPost, path,
		jsonBytes(t, databaseSchemaBody("app2", "pg-main", "app")), nil)
	wantAPIError(t, rec, http.StatusConflict, codeAlreadyExists)

	rec = fx.call(t, apiToolDatabaseWrite, http.MethodPost, path,
		jsonBytes(t, databaseSchemaBody("", "maria", "app")), nil)
	wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)

	rec = fx.call(t, apiToolDatabaseWrite, http.MethodPost, apiPathDatabaseServers+"/missing/databases",
		jsonBytes(t, databaseSchemaBody("", "", "app")), nil)
	wantAPIError(t, rec, http.StatusNotFound, codeDatabaseServerNotFound)

	rec = fx.call(t, apiToolDatabaseWrite, http.MethodPost, path,
		jsonBytes(t, databaseSchemaBody("", "", "")), nil)
	wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
}

func TestAPIDatabaseSchemaDeleteEndpoint(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	fx.addServer(t, "pg-main")
	fx.addDatabase(t, "app", "pg-main")
	path := apiPathDatabaseDatabases + "/app?confirm=app"

	wantAPIError(t, fx.call(t, apiToolDatabaseDelete, http.MethodDelete, path, nil, nil),
		http.StatusPreconditionRequired, codePreconditionRequired)

	wantAPIError(t, fx.call(t, apiToolDatabaseDelete, http.MethodDelete, path, nil,
		map[string]string{"If-Match": `"dbserver:app:1"`}),
		http.StatusUnprocessableEntity, codeArgsInvalid)

	wantAPIError(t, fx.call(t, apiToolDatabaseDelete, http.MethodDelete, path, nil,
		map[string]string{"If-Match": `"db:pg-main:2"`}),
		http.StatusConflict, codeVersionConflict)

	rec := fx.call(t, apiToolDatabaseDelete, http.MethodDelete, path, nil,
		map[string]string{"If-Match": `"db:pg-main:1"`})
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("delete schema = %d, body %q", rec.Code, rec.Body)
	}
	wantAPIError(t, fx.do(t, http.MethodGet, apiPathDatabaseDatabases+"/app", nil, ""),
		http.StatusNotFound, codeDatabaseNotFound)
	if rec = fx.do(t, http.MethodGet, apiPathDatabaseServers+"/pg-main", nil, ""); rec.Code != http.StatusOK {
		t.Fatalf("parent server after schema delete = %d", rec.Code)
	}
	wantAPIError(t, fx.call(t, apiToolDatabaseDelete, http.MethodDelete, path, nil,
		map[string]string{"If-Match": `"db:pg-main:1"`}), http.StatusNotFound, codeDatabaseNotFound)

	// A schema whose parent is gone cannot be guarded; the parent is 404.
	fx.addServer(t, "solo")
	fx.addDatabase(t, "orphan", "solo")
	if err := fx.repo.DeleteServer(context.Background(), "solo"); err != nil {
		t.Fatalf("delete solo: %v", err)
	}
	wantAPIError(t, fx.call(t, apiToolDatabaseDelete, http.MethodDelete,
		apiPathDatabaseDatabases+"/orphan?confirm=orphan", nil,
		map[string]string{"If-Match": `"db:solo:1"`}),
		http.StatusNotFound, codeDatabaseServerNotFound)
}

// assertDatabaseUpdateRejects pins the 422/404 side of a server PUT: a malformed
// or foreign If-Match, a body id that disagrees with the path, and an engine
// outside the closed set. None of them may write.
func assertDatabaseUpdateRejects(t *testing.T, fx *databaseWriteFixture, path string, body []byte) {
	t.Helper()
	for _, bad := range []string{"db:pg-main:1", `"cron:pg-main:1"`, `"db:other:1"`, `"db:pg-main:07"`} {
		wantAPIError(t, fx.call(t, apiToolDatabaseWrite, http.MethodPut, path, body,
			map[string]string{"If-Match": bad}), http.StatusUnprocessableEntity, codeArgsInvalid)
	}

	wantAPIError(t, fx.call(t, apiToolDatabaseWrite, http.MethodPut, apiPathDatabaseServers+"/nope",
		body, map[string]string{"If-Match": `"db:nope:1"`}),
		http.StatusNotFound, codeDatabaseServerNotFound)

	in := databaseServerBody("pg-main")
	in.ID = "other"
	wantAPIError(t, fx.call(t, apiToolDatabaseWrite, http.MethodPut, path, jsonBytes(t, in),
		map[string]string{"If-Match": `"db:pg-main:1"`}),
		http.StatusUnprocessableEntity, codeArgsInvalid)

	in = databaseServerBody("pg-main")
	in.Engine = "mysql"
	wantAPIError(t, fx.call(t, apiToolDatabaseWrite, http.MethodPut, path, jsonBytes(t, in),
		map[string]string{"If-Match": `"db:pg-main:1"`}),
		http.StatusUnprocessableEntity, codeArgsInvalid)
}
