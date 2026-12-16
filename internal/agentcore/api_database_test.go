package agentcore

// P4d-2 tests for the read-only database-registry surface. Every test runs
// against a real node database created by store.OpenNode and rows written
// through databaserepo, because the endpoints are readers over that schema: a
// fake repo would pin the handlers but not the rows they depend on.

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

	"saopanel/internal/core/databaserepo"
	"saopanel/internal/core/store"
	"saopanel/pkg/agentapi"
)

// databaseFixture is a server whose only wired input is a real agent database.
type databaseFixture struct {
	s     *APIServer
	repo  *databaserepo.Repo
	clock *apiTestClock
}

func newDatabaseFixture(t *testing.T) *databaseFixture {
	t.Helper()
	db, err := store.OpenNode(context.Background(), filepath.Join(t.TempDir(), "state", "node.db"))
	if err != nil {
		t.Fatalf("node db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s, clock := newTestAPIServer(t, APIOptions{DB: db})
	return &databaseFixture{
		s: s, repo: databaserepo.New(db.SQL(), "n_test", clock.Now), clock: clock,
	}
}

// addServer inserts one server one clock minute after the previous row, so the
// list's created_at ordering is deterministic.
func (fx *databaseFixture) addServer(t *testing.T, srv databaserepo.Server) databaserepo.Server {
	t.Helper()
	fx.clock.at = fx.clock.at.Add(time.Minute)
	out, err := fx.repo.CreateServer(context.Background(), srv)
	if err != nil {
		t.Fatalf("create server %s: %v", srv.ID, err)
	}
	return out
}

func (fx *databaseFixture) addDatabase(t *testing.T, row databaserepo.Database) databaserepo.Database {
	t.Helper()
	fx.clock.at = fx.clock.at.Add(time.Minute)
	out, err := fx.repo.CreateDatabase(context.Background(), row)
	if err != nil {
		t.Fatalf("create database %s: %v", row.ID, err)
	}
	return out
}

func (fx *databaseFixture) addBackup(t *testing.T, row databaserepo.Backup) databaserepo.Backup {
	t.Helper()
	fx.clock.at = fx.clock.at.Add(time.Minute)
	out, err := fx.repo.CreateBackup(context.Background(), row)
	if err != nil {
		t.Fatalf("create backup %s: %v", row.ID, err)
	}
	return out
}

// seed writes pg-main (with two schemas) then maria (with none), so a server
// with children and a server without can be told apart.
func (fx *databaseFixture) seed(t *testing.T) map[string]databaserepo.Server {
	t.Helper()
	rows := make(map[string]databaserepo.Server, 2)
	rows["pg-main"] = fx.addServer(t, databaserepo.Server{
		ID: "pg-main", Engine: databaserepo.EnginePostgreSQL, Name: "Postgres Main",
		Listen: "127.0.0.1:5432", ManagementMode: databaserepo.ManagementAdopted,
		Version: "16.2",
		// A registered admin secret: the DTO must say so without echoing the path.
		SecretRef: "/var/lib/saopanel/state/secrets/databases/pg-main.dsn",
	})
	rows["maria"] = fx.addServer(t, databaserepo.Server{
		ID: "maria", Engine: databaserepo.EngineMariaDB, Name: "MariaDB",
		Listen: "/run/mysqld/mysqld.sock", ManagementMode: databaserepo.ManagementManaged,
		Version: "11.4.2",
	})
	fx.addDatabase(t, databaserepo.Database{
		ID: "analytics", ServerID: "pg-main", Name: "analytics",
		Charset: "utf8mb4", Purpose: "metrics rollups",
	})
	fx.addDatabase(t, databaserepo.Database{
		ID: "app", ServerID: "pg-main", Name: "app",
		Charset: "utf8mb4", Purpose: "site data",
	})
	return rows
}

// seedBackups writes two dumps for schema app: the list must answer newest
// first, so the insertion order cannot pass by accident.
func (fx *databaseFixture) seedBackups(t *testing.T) map[string]databaserepo.Backup {
	t.Helper()
	rows := make(map[string]databaserepo.Backup, 2)
	rows["bk_old"] = fx.addBackup(t, databaserepo.Backup{
		ID: "bk_old", DatabaseID: "app", Name: "app-20261201",
		Path: "/var/lib/saopanel/backups/app-20261201.sql.gz", SizeBytes: 1024,
		SHA256: "0ld", State: databaserepo.BackupReady,
	})
	rows["bk_new"] = fx.addBackup(t, databaserepo.Backup{
		ID: "bk_new", DatabaseID: "app", Name: "app-20261204",
		Path: "/var/lib/saopanel/backups/app-20261204.sql.gz", SizeBytes: 2048,
		SHA256: "9f2c", State: databaserepo.BackupFailed,
	})
	return rows
}

// do sends one authenticated request, with optional extra headers.
func (fx *databaseFixture) do(t *testing.T, method, path string, hdr map[string]string) *httptest.ResponseRecorder {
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

// wantDatabaseServer is the whole DTO expected from one row. HasSecret is the
// only projection of SecretRef: no other field may carry it.
func wantDatabaseServer(row databaserepo.Server) agentapi.DatabaseServer {
	return agentapi.DatabaseServer{
		ID:              row.ID,
		Engine:          string(row.Engine),
		Name:            row.Name,
		Listen:          row.Listen,
		ManagementMode:  string(row.ManagementMode),
		Version:         row.Version,
		ResourceVersion: row.ResourceVersion,
		HasSecret:       row.SecretRef != "",
		CreatedAt:       row.CreatedAt,
		UpdatedAt:       row.UpdatedAt,
	}
}

func wantDatabase(row databaserepo.Database) agentapi.Database {
	return agentapi.Database{
		ID:              row.ID,
		ServerID:        row.ServerID,
		Name:            row.Name,
		Charset:         row.Charset,
		Purpose:         row.Purpose,
		ResourceVersion: row.ResourceVersion,
		ETag:            row.ETag(),
	}
}

func wantDatabaseBackup(row databaserepo.Backup) agentapi.DatabaseBackup {
	return agentapi.DatabaseBackup{
		ID:         row.ID,
		ServerID:   row.ServerID,
		DatabaseID: row.DatabaseID,
		Name:       row.Name,
		Path:       row.Path,
		SizeBytes:  row.SizeBytes,
		SHA256:     row.SHA256,
		State:      string(row.State),
		Scope:      string(row.Scope),
		CreatedAt:  row.CreatedAt,
	}
}

func TestAPIDatabaseServerList(t *testing.T) {
	fx := newDatabaseFixture(t)
	rows := fx.seed(t)

	rec := fx.do(t, http.MethodGet, apiPathDatabaseServers, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	list := dataAs[agentapi.DatabaseServerList](t, envelopeOf(t, rec))
	if len(list.Items) != 2 {
		t.Fatalf("items = %+v, want two servers", list.Items)
	}
	if ids := []string{list.Items[0].ID, list.Items[1].ID}; !slices.Equal(ids, []string{"pg-main", "maria"}) {
		t.Fatalf("order = %v, want pg-main,maria (created_at)", ids)
	}
	for i, key := range []string{"pg-main", "maria"} {
		if got, want := list.Items[i], wantDatabaseServer(rows[key]); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s = %+v, want %+v", key, got, want)
		}
	}
	if !list.Items[0].HasSecret {
		t.Fatal("pg-main has a secret ref but has_secret is false")
	}
	if list.Items[1].HasSecret {
		t.Fatal("maria has no secret ref but has_secret is true")
	}
	if body := rec.Body.String(); strings.Contains(body, "secret_ref") ||
		strings.Contains(body, "/var/lib/saopanel/state/secrets") {
		t.Fatalf("list leaks the secret reference: %s", body)
	}
}

func TestAPIDatabaseServerListEmpty(t *testing.T) {
	fx := newDatabaseFixture(t)
	rec := fx.do(t, http.MethodGet, apiPathDatabaseServers, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	list := dataAs[agentapi.DatabaseServerList](t, envelopeOf(t, rec))
	if list.Items == nil || len(list.Items) != 0 {
		t.Fatalf("items = %v, want an empty array", list.Items)
	}
	if !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("empty list encoded as null: %s", rec.Body)
	}
}

func TestAPIDatabaseServerGet(t *testing.T) {
	fx := newDatabaseFixture(t)
	rows := fx.seed(t)
	want := wantDatabaseServer(rows["pg-main"])

	rec := fx.do(t, http.MethodGet, apiPathDatabaseServers+"/pg-main", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("ETag"); got != `"db:pg-main:1"` {
		t.Fatalf("ETag = %q, want \"db:pg-main:1\"", got)
	}
	if got := dataAs[agentapi.DatabaseServer](t, envelopeOf(t, rec)); !reflect.DeepEqual(got, want) {
		t.Fatalf("server = %+v, want %+v", got, want)
	}
	if body := rec.Body.String(); strings.Contains(body, "/var/lib/saopanel/state/secrets") {
		t.Fatalf("get leaks the secret reference: %s", body)
	}

	for _, inm := range []string{`"db:pg-main:1"`, `W/"db:pg-main:1"`, `"db:pg-main:0", "db:pg-main:1"`} {
		rec = fx.do(t, http.MethodGet, apiPathDatabaseServers+"/pg-main",
			map[string]string{"If-None-Match": inm})
		if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
			t.Fatalf("conditional get %q = %d, body %q", inm, rec.Code, rec.Body)
		}
		if got := rec.Header().Get("ETag"); got != `"db:pg-main:1"` {
			t.Fatalf("304 ETag = %q", got)
		}
	}

	rec = fx.do(t, http.MethodGet, apiPathDatabaseServers+"/pg-main",
		map[string]string{"If-None-Match": `"db:pg-main:0"`})
	if rec.Code != http.StatusOK {
		t.Fatalf("stale validator status = %d, want 200", rec.Code)
	}
}

func TestAPIDatabaseServerGetNotFound(t *testing.T) {
	fx := newDatabaseFixture(t)
	rec := fx.do(t, http.MethodGet, apiPathDatabaseServers+"/absent", nil)
	wantAPIError(t, rec, http.StatusNotFound, codeDatabaseServerNotFound)
}

func TestAPIDatabaseList(t *testing.T) {
	fx := newDatabaseFixture(t)
	fx.seed(t)

	rec := fx.do(t, http.MethodGet, apiPathDatabaseServers+"/pg-main/databases", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	list := dataAs[agentapi.DatabaseList](t, envelopeOf(t, rec))
	if len(list.Items) != 2 {
		t.Fatalf("items = %+v, want two schemas", list.Items)
	}
	if ids := []string{list.Items[0].ID, list.Items[1].ID}; !slices.Equal(ids, []string{"analytics", "app"}) {
		t.Fatalf("order = %v, want name order", ids)
	}
	for i, want := range []agentapi.Database{wantDatabase(fx.getDatabase(t, "analytics")), wantDatabase(fx.getDatabase(t, "app"))} {
		if !reflect.DeepEqual(list.Items[i], want) {
			t.Fatalf("item %d = %+v, want %+v", i, list.Items[i], want)
		}
	}

	// A known server with no schemas is an empty array, not a 404.
	rec = fx.do(t, http.MethodGet, apiPathDatabaseServers+"/maria/databases", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("empty status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	empty := dataAs[agentapi.DatabaseList](t, envelopeOf(t, rec))
	if empty.Items == nil || len(empty.Items) != 0 {
		t.Fatalf("empty items = %v, want an empty array", empty.Items)
	}

	// An unknown parent is 404: the server is gone, not childless.
	rec = fx.do(t, http.MethodGet, apiPathDatabaseServers+"/absent/databases", nil)
	wantAPIError(t, rec, http.StatusNotFound, codeDatabaseServerNotFound)
}

func (fx *databaseFixture) getDatabase(t *testing.T, id string) databaserepo.Database {
	t.Helper()
	row, err := fx.repo.GetDatabase(context.Background(), id)
	if err != nil {
		t.Fatalf("get database %s: %v", id, err)
	}
	return row
}

func TestAPIDatabaseGet(t *testing.T) {
	fx := newDatabaseFixture(t)
	fx.seed(t)
	want := wantDatabase(fx.getDatabase(t, "app"))

	rec := fx.do(t, http.MethodGet, apiPathDatabaseDatabases+"/app", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("ETag"); got != `"dbserver:app:1"` {
		t.Fatalf("ETag = %q, want \"dbserver:app:1\"", got)
	}
	got := dataAs[agentapi.Database](t, envelopeOf(t, rec))
	if !reflect.DeepEqual(got, want) || got.ETag != rec.Header().Get("ETag") {
		t.Fatalf("database = %+v, want %+v", got, want)
	}

	rec = fx.do(t, http.MethodGet, apiPathDatabaseDatabases+"/app",
		map[string]string{"If-None-Match": `"dbserver:app:1"`})
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Fatalf("conditional get = %d, body %q", rec.Code, rec.Body)
	}
}

func TestAPIDatabaseGetNotFound(t *testing.T) {
	fx := newDatabaseFixture(t)
	rec := fx.do(t, http.MethodGet, apiPathDatabaseDatabases+"/absent", nil)
	wantAPIError(t, rec, http.StatusNotFound, codeDatabaseNotFound)
}

func TestAPIDatabaseBackupList(t *testing.T) {
	fx := newDatabaseFixture(t)
	fx.seed(t)
	rows := fx.seedBackups(t)

	rec := fx.do(t, http.MethodGet, apiPathDatabaseDatabases+"/app/backups", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	list := dataAs[agentapi.DatabaseBackupList](t, envelopeOf(t, rec))
	if len(list.Items) != 2 {
		t.Fatalf("items = %+v, want two backups", list.Items)
	}
	if ids := []string{list.Items[0].ID, list.Items[1].ID}; !slices.Equal(ids, []string{"bk_new", "bk_old"}) {
		t.Fatalf("order = %v, want newest first", ids)
	}
	for i, key := range []string{"bk_new", "bk_old"} {
		if want := wantDatabaseBackup(rows[key]); !reflect.DeepEqual(list.Items[i], want) {
			t.Fatalf("%s = %+v, want %+v", key, list.Items[i], want)
		}
	}

	// analytics exists but has no dumps: [] rather than 404.
	rec = fx.do(t, http.MethodGet, apiPathDatabaseDatabases+"/analytics/backups", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("empty backups = %d %s", rec.Code, rec.Body)
	}

	rec = fx.do(t, http.MethodGet, apiPathDatabaseDatabases+"/absent/backups", nil)
	wantAPIError(t, rec, http.StatusNotFound, codeDatabaseNotFound)
}

func TestAPIDatabaseBackupGet(t *testing.T) {
	fx := newDatabaseFixture(t)
	fx.seed(t)
	rows := fx.seedBackups(t)

	rec := fx.do(t, http.MethodGet, apiPathDatabaseBackups+"/bk_new", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("ETag"); got != "" {
		t.Fatalf("ETag = %q, want none: a backup has no resource_version", got)
	}
	if got, want := dataAs[agentapi.DatabaseBackup](t, envelopeOf(t, rec)), wantDatabaseBackup(rows["bk_new"]); !reflect.DeepEqual(got, want) {
		t.Fatalf("backup = %+v, want %+v", got, want)
	}

	rec = fx.do(t, http.MethodGet, apiPathDatabaseBackups+"/absent", nil)
	wantAPIError(t, rec, http.StatusNotFound, codeDatabaseBackupNotFound)
}
