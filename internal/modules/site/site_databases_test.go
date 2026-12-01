package site

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/approval"
	sitemodel "saopanel/internal/site"
)

type fakeBindings struct {
	rows      []sitemodel.SiteDatabase
	listErr   error
	bindErr   error
	unbindErr error
}

func (f *fakeBindings) ListSiteDatabases(_ context.Context, siteID string) ([]sitemodel.SiteDatabase, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	out := make([]sitemodel.SiteDatabase, 0, len(f.rows))
	for _, row := range f.rows {
		if row.SiteID == siteID {
			out = append(out, row)
		}
	}
	return out, nil
}

func (f *fakeBindings) BindSiteDatabase(_ context.Context, siteID, serverID, databaseID, purpose string) (sitemodel.SiteDatabase, error) {
	if f.bindErr != nil {
		return sitemodel.SiteDatabase{}, f.bindErr
	}
	for i := range f.rows {
		if f.rows[i].SiteID == siteID && f.rows[i].DatabaseID == databaseID {
			f.rows[i].Purpose = purpose
			return f.rows[i], nil
		}
	}
	row := sitemodel.SiteDatabase{
		SiteID: siteID, ServerID: serverID, DatabaseID: databaseID,
		DatabaseName: "appdb", Engine: "mysql", ServerListen: "/run/mysql.sock",
		ManagementMode: "managed", Purpose: purpose, CreatedAt: time.Now().UTC(),
	}
	f.rows = append(f.rows, row)
	return row, nil
}

func (f *fakeBindings) UnbindSiteDatabase(_ context.Context, siteID, databaseID string) error {
	if f.unbindErr != nil {
		return f.unbindErr
	}
	for i := range f.rows {
		if f.rows[i].SiteID == siteID && f.rows[i].DatabaseID == databaseID {
			f.rows = append(f.rows[:i], f.rows[i+1:]...)
			return nil
		}
	}
	return sitemodel.ErrSiteDatabaseNotFound
}

func newBindingModule(t *testing.T) (*Module, *fakeBindings) {
	t.Helper()
	st := newFakeStore()
	st.rows["blog"] = sitemodel.Site{ID: "blog", Name: "blog", Domains: []string{"blog.example"}}
	b := &fakeBindings{}
	return New(Deps{Store: st, Bindings: b, Logger: testLogger()}), b
}

func adminContext() context.Context {
	return approval.WithRole(context.Background(), "admin")
}

func TestSiteDatabasesRequireAdminAndASite(t *testing.T) {
	m, b := newBindingModule(t)
	if _, err := m.SiteDatabases(context.Background(), "blog"); codeOf(err) != CodeAdminRequired {
		t.Fatalf("anonymous list error = %v", err)
	}
	if _, err := m.SiteDatabases(adminContext(), "missing"); codeOf(err) != CodeSiteNotFound {
		t.Fatalf("missing site error = %v", err)
	}
	b.rows = []sitemodel.SiteDatabase{{
		SiteID: "blog", ServerID: "mariadb", DatabaseID: "mariadb:appdb",
		DatabaseName: "appdb", Engine: "mysql",
	}}
	res, err := m.SiteDatabases(adminContext(), "blog")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if res.Count != 1 || res.Databases[0].DatabaseName != "appdb" {
		t.Fatalf("list = %+v", res)
	}
}

func TestBindSiteDatabaseValidatesInputAndMapsStoreErrors(t *testing.T) {
	m, b := newBindingModule(t)
	ctx := adminContext()
	cases := []struct {
		name string
		in   BindSiteDatabaseInput
		code string
	}{
		{"empty server", BindSiteDatabaseInput{DatabaseID: "mariadb:appdb"}, CodeDatabaseBindingInvalid},
		{"empty database", BindSiteDatabaseInput{ServerID: "mariadb"}, CodeDatabaseBindingInvalid},
		{"control purpose", BindSiteDatabaseInput{
			ServerID: "mariadb", DatabaseID: "mariadb:appdb", Purpose: "bad\npurpose",
		}, CodeDatabaseBindingInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := m.BindSiteDatabase(ctx, "blog", tc.in); codeOf(err) != tc.code {
				t.Fatalf("error = %v, want %s", err, tc.code)
			}
		})
	}

	b.bindErr = sitemodel.ErrDatabaseServerNotFound
	if _, err := m.BindSiteDatabase(ctx, "blog", BindSiteDatabaseInput{
		ServerID: "missing", DatabaseID: "missing:db",
	}); codeOf(err) != CodeDatabaseServerNotFound {
		t.Fatalf("server error = %v", err)
	}
	b.bindErr = sitemodel.ErrDatabaseNotFound
	if _, err := m.BindSiteDatabase(ctx, "blog", BindSiteDatabaseInput{
		ServerID: "mariadb", DatabaseID: "mariadb:missing",
	}); codeOf(err) != CodeDatabaseNotFound {
		t.Fatalf("database error = %v", err)
	}

	b.bindErr = nil
	row, err := m.BindSiteDatabase(ctx, "blog", BindSiteDatabaseInput{
		ServerID: "mariadb", DatabaseID: "mariadb:appdb", Purpose: "primary",
	})
	if err != nil {
		t.Fatalf("bind: %v", err)
	}
	if row.Purpose != "primary" || row.DatabaseID != "mariadb:appdb" {
		t.Fatalf("row = %+v", row)
	}
}

func TestUnbindSiteDatabaseRequiresTheDatabaseName(t *testing.T) {
	m, b := newBindingModule(t)
	b.rows = []sitemodel.SiteDatabase{{
		SiteID: "blog", DatabaseID: "mariadb:appdb", DatabaseName: "appdb",
	}}
	ctx := adminContext()
	if err := m.UnbindSiteDatabase(ctx, "blog", "mariadb:appdb", "wrong"); codeOf(err) != CodeConfirmRequired {
		t.Fatalf("wrong confirm error = %v", err)
	}
	if err := m.UnbindSiteDatabase(ctx, "blog", "mariadb:missing", "appdb"); codeOf(err) != CodeDatabaseBindingNotFound {
		t.Fatalf("missing binding error = %v", err)
	}
	if err := m.UnbindSiteDatabase(ctx, "blog", "mariadb:appdb", "appdb"); err != nil {
		t.Fatalf("unbind: %v", err)
	}
	if len(b.rows) != 0 {
		t.Fatalf("rows = %+v", b.rows)
	}
}

func doAdminSiteRequest(m *Module, method, path, body string) *httptest.ResponseRecorder {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.HTTP().ServeHTTP(w, r.WithContext(approval.WithRole(r.Context(), "admin")))
	})
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestSiteDatabaseHTTPRequiresAdminAndConfirmsUnbind(t *testing.T) {
	m, b := newBindingModule(t)
	rec := doSiteRequest(m, http.MethodGet, "/sites/blog/databases", "")
	if rec.Code != http.StatusForbidden || responseCode(t, rec) != CodeAdminRequired {
		t.Fatalf("anonymous status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doSiteRequest(m, http.MethodPost, "/sites/blog/databases",
		`{"server_id":"mariadb","database_id":"mariadb:appdb"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("anonymous bind status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doSiteRequest(m, http.MethodDelete,
		"/sites/blog/databases/mariadb%3Aappdb?confirm=appdb", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("anonymous unbind status=%d body=%s", rec.Code, rec.Body.String())
	}
	b.bindErr = sitemodel.ErrDatabaseNotFound
	rec = doAdminSiteRequest(m, http.MethodPost, "/sites/blog/databases",
		`{"server_id":"mariadb","database_id":"mariadb:missing"}`)
	if rec.Code != http.StatusNotFound || responseCode(t, rec) != CodeDatabaseNotFound {
		t.Fatalf("missing database status=%d body=%s", rec.Code, rec.Body.String())
	}
	b.bindErr = nil

	rec = doAdminSiteRequest(m, http.MethodPost, "/sites/blog/databases",
		`{"server_id":"mariadb","database_id":"mariadb:appdb","purpose":"primary"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("bind status=%d body=%s", rec.Code, rec.Body.String())
	}
	var bound struct {
		Database sitemodel.SiteDatabase `json:"database"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &bound); err != nil {
		t.Fatalf("decode bind: %v", err)
	}
	if bound.Database.DatabaseID != "mariadb:appdb" || len(b.rows) != 1 {
		t.Fatalf("bound=%+v rows=%+v", bound.Database, b.rows)
	}

	rec = doAdminSiteRequest(m, http.MethodDelete,
		"/sites/blog/databases/mariadb%3Aappdb?confirm=wrong", "")
	if rec.Code != http.StatusUnprocessableEntity || responseCode(t, rec) != CodeConfirmRequired {
		t.Fatalf("bad confirm status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doAdminSiteRequest(m, http.MethodDelete,
		"/sites/blog/databases/mariadb%3Aappdb?confirm=appdb", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("unbind status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(b.rows) != 0 {
		t.Fatalf("rows after unbind = %+v", b.rows)
	}

	rec = doAdminSiteRequest(m, http.MethodGet, "/sites/missing/databases", "")
	if rec.Code != http.StatusNotFound || responseCode(t, rec) != CodeSiteNotFound {
		t.Fatalf("missing site status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestSiteDatabaseHTTPErrorMappings(t *testing.T) {
	t.Run("no admin", func(t *testing.T) {
		m, _ := newBindingModule(t)
		rec := doSiteRequest(m, http.MethodGet, "/sites/blog/databases", "")
		if rec.Code != http.StatusForbidden || responseCode(t, rec) != CodeAdminRequired {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("unknown server", func(t *testing.T) {
		m, b := newBindingModule(t)
		b.bindErr = sitemodel.ErrDatabaseServerNotFound
		rec := doAdminSiteRequest(m, http.MethodPost, "/sites/blog/databases",
			`{"server_id":"missing","database_id":"missing:appdb"}`)
		if rec.Code != http.StatusNotFound || responseCode(t, rec) != CodeDatabaseServerNotFound {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("unknown database", func(t *testing.T) {
		m, b := newBindingModule(t)
		b.bindErr = sitemodel.ErrDatabaseNotFound
		rec := doAdminSiteRequest(m, http.MethodPost, "/sites/blog/databases",
			`{"server_id":"mariadb","database_id":"mariadb:missing"}`)
		if rec.Code != http.StatusNotFound || responseCode(t, rec) != CodeDatabaseNotFound {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("unknown binding", func(t *testing.T) {
		m, _ := newBindingModule(t)
		rec := doAdminSiteRequest(m, http.MethodDelete,
			"/sites/blog/databases/mariadb%3Amissing?confirm=missing", "")
		if rec.Code != http.StatusNotFound || responseCode(t, rec) != CodeDatabaseBindingNotFound {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("no binding store", func(t *testing.T) {
		st := newFakeStore()
		st.rows["blog"] = sitemodel.Site{ID: "blog", Name: "blog", Domains: []string{"blog.example"}}
		m := New(Deps{Store: st, Logger: testLogger()})
		rec := doAdminSiteRequest(m, http.MethodGet, "/sites/blog/databases", "")
		if rec.Code != http.StatusServiceUnavailable || responseCode(t, rec) != CodeDatabaseBindingStore {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("binding invalid", func(t *testing.T) {
		m, _ := newBindingModule(t)
		rec := doAdminSiteRequest(m, http.MethodPost, "/sites/blog/databases", `{}`)
		if rec.Code != http.StatusUnprocessableEntity || responseCode(t, rec) != CodeDatabaseBindingInvalid {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})
}
