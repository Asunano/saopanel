package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/approval"
)

func TestRegisterListAndSchema(t *testing.T) {
	h := newHarness(t)
	sink := captureAudit(t)
	src := h.register(t)
	if !src.ReadOnly || src.QueryEnabled || src.HasSecret {
		t.Fatalf("source = %+v", src)
	}
	list, err := h.module.List(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if list.Count != 1 || !list.SQLiteEnabled || len(list.AllowDirs) != 1 {
		t.Fatalf("list = %+v", list)
	}
	schema, err := h.module.Schema(context.Background(), "app")
	if err != nil {
		t.Fatalf("schema: %v", err)
	}
	if schema.Truncated {
		t.Fatal("schema unexpectedly truncated")
	}
	names := map[string]Table{}
	for _, table := range schema.Tables {
		names[table.Name] = table
	}
	users, ok := names["users"]
	if !ok {
		t.Fatalf("users missing: %+v", schema.Tables)
	}
	if len(users.Columns) != 4 || users.Columns[2].Name != "password" {
		t.Fatalf("users columns = %+v", users.Columns)
	}
	if len(users.Indexes) == 0 || users.RowsEstimate <= 0 {
		t.Fatalf("users index/estimate = %+v", users)
	}
	if !sink.has("database.register") || !sink.has("database.schema") {
		t.Fatalf("audit events = %+v", sink.events)
	}
	info, err := os.Stat(filepath.Join(h.dataDir, "secrets", "databases"))
	if err != nil {
		t.Fatalf("secret dir: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Fatalf("secret dir mode = %o", info.Mode().Perm())
	}
}

func TestQueryReadOnlyRedactionAndLimits(t *testing.T) {
	h := newHarness(t)
	h.register(t)
	ctx := approval.WithActor(context.Background(), "tester")

	if _, err := h.module.Query(ctx, "app", "SELECT 1"); codeOf(err) != CodeQueryDisabled {
		t.Fatalf("query disabled err = %v", err)
	}
	if _, err := h.module.SetQueryEnabled(ctx, "app", true); err != nil {
		t.Fatalf("enable: %v", err)
	}
	res, err := h.module.Query(ctx, "app", "SELECT id, name, password, token FROM users ORDER BY id")
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if res.ReturnedRows != 2 || len(res.Rows) != 2 {
		t.Fatalf("rows = %+v", res)
	}
	if res.Rows[0]["name"] != "alice" {
		t.Fatalf("name = %#v", res.Rows[0]["name"])
	}
	if res.Rows[0]["password"] != "[redacted]" || res.Rows[0]["token"] != "[redacted]" {
		t.Fatalf("not redacted: %+v", res.Rows[0])
	}
	if len(res.RedactedColumns) < 2 {
		t.Fatalf("redacted columns = %+v", res.RedactedColumns)
	}

	assertDenied(t, h, ctx)

	res, err = h.module.Query(ctx, "app", "SELECT * FROM notes")
	if err != nil {
		t.Fatalf("notes: %v", err)
	}
	if !res.Truncated || res.ReturnedRows != maxQueryRows {
		t.Fatalf("notes result = %+v", res)
	}

	long := "SELECT 1 /* " + strings.Repeat("x", maxSQLBytes) + " */"
	if _, err := h.module.Query(ctx, "app", long); codeOf(err) != CodeSQLTooLong {
		t.Fatalf("long sql err = %v", err)
	}

	preview, err := h.module.Preview(ctx, "app", PreviewInput{Table: "users"})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if preview.ReturnedRows != 2 || preview.Rows[0]["password"] != "[redacted]" {
		t.Fatalf("preview = %+v", preview)
	}
}

func assertDenied(t *testing.T, h *harness, ctx context.Context) {
	t.Helper()
	for _, tc := range []struct {
		sql  string
		code string
	}{
		{"INSERT INTO users(name) VALUES ('x')", CodeReadOnly},
		{"CREATE TABLE x (id INTEGER)", CodeReadOnly},
		{"SELECT 1; SELECT 2", CodeQueryDenied},
		{"ATTACH DATABASE '/tmp/x' AS x", CodeQueryDenied},
	} {
		if _, err := h.module.Query(ctx, "app", tc.sql); codeOf(err) != tc.code {
			t.Fatalf("%q: err = %v, want %s", tc.sql, err, tc.code)
		}
	}
}

func TestPathRules(t *testing.T) {
	h := newHarness(t)
	disabled := New(Deps{DB: h.panelDB.SQL(), Writer: h.writer, DataDir: h.dataDir})
	if _, err := disabled.RegisterSource(context.Background(), RegisterInput{ID: "x", SQLitePath: h.target}); codeOf(err) != CodeSQLiteDisabled {
		t.Fatalf("empty allow dirs err = %v", err)
	}
	if _, err := h.module.RegisterSource(context.Background(), RegisterInput{ID: "x", SQLitePath: h.targetDir + string(filepath.Separator) + ".." + string(filepath.Separator) + "app.db"}); codeOf(err) != CodePathInvalid {
		t.Fatalf("dotdot err = %v", err)
	}
	outside := filepath.Join(t.TempDir(), "outside.db")
	if err := os.WriteFile(outside, []byte("not a db"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.module.RegisterSource(context.Background(), RegisterInput{ID: "x", SQLitePath: outside}); codeOf(err) != CodePathOutside {
		t.Fatalf("outside err = %v", err)
	}
	if _, err := h.module.RegisterSource(context.Background(), RegisterInput{ID: "x", SQLitePath: h.targetDir}); codeOf(err) != CodeNotRegular {
		t.Fatalf("dir err = %v", err)
	}

	protected := New(Deps{DB: h.panelDB.SQL(), Writer: h.writer, DataDir: h.dataDir, AllowDirs: []string{h.dataDir}})
	if _, err := protected.RegisterSource(context.Background(), RegisterInput{ID: "x", SQLitePath: filepath.Join(h.dataDir, "saopanel.db")}); codeOf(err) != CodePathProtected {
		t.Fatalf("panel db err = %v", err)
	}
	appDB := filepath.Join(h.dataDir, "apps", "x.db")
	if err := os.MkdirAll(filepath.Dir(appDB), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(appDB, []byte("not a db"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := protected.RegisterSource(context.Background(), RegisterInput{ID: "x", SQLitePath: appDB}); codeOf(err) != CodePathProtected {
		t.Fatalf("app db err = %v", err)
	}

	link := filepath.Join(h.targetDir, "escape.db")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip("symlink unavailable: " + err.Error())
	}
	if _, err := h.module.RegisterSource(context.Background(), RegisterInput{ID: "x", SQLitePath: link}); codeOf(err) != CodePathOutside {
		t.Fatalf("symlink err = %v", err)
	}
}

func TestDriverLevelReadOnlyAndTimeout(t *testing.T) {
	h := newHarness(t)
	db, err := openSQLite(context.Background(), h.target)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	if _, err := db.ExecContext(context.Background(), "INSERT INTO notes(body) VALUES ('x')"); codeOf(sqliteError(err)) != CodeReadOnly {
		t.Fatalf("driver write err = %v", err)
	}
	if code := codeOf(sqliteError(context.DeadlineExceeded)); code != CodeTimeout {
		t.Fatalf("timeout mapping = %s", code)
	}
}

func TestRunBoundedHonorsContext(t *testing.T) {
	h := newHarness(t)
	db, err := openSQLite(context.Background(), h.target)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	_, err = runBounded(ctx, db,
		`WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c LIMIT 100000000)
		 SELECT count(*) FROM c`, 200, 256<<10)
	if codeOf(err) != CodeTimeout {
		t.Fatalf("heavy query err = %v", err)
	}
}

func TestByteTruncation(t *testing.T) {
	h := newHarness(t)
	path := filepath.Join(h.targetDir, "big.db")
	db, err := sql.Open("sqlite", sqliteFileURI(path))
	if err != nil {
		t.Fatalf("open big: %v", err)
	}
	if _, err := db.Exec(`CREATE TABLE large (body TEXT)`); err != nil {
		t.Fatalf("create large: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO large(body) VALUES (?)`, strings.Repeat("x", 300<<10)); err != nil {
		t.Fatalf("insert large: %v", err)
	}
	db.Close()
	if _, err := h.module.RegisterSource(context.Background(), RegisterInput{
		ID: "big", Engine: "sqlite", SQLitePath: path,
	}); err != nil {
		t.Fatalf("register big: %v", err)
	}
	ctx := approval.WithActor(context.Background(), "tester")
	if _, err := h.module.SetQueryEnabled(ctx, "big", true); err != nil {
		t.Fatalf("enable big: %v", err)
	}
	res, err := h.module.Query(ctx, "big", "SELECT body FROM large")
	if err != nil {
		t.Fatalf("query big: %v", err)
	}
	if !res.Truncated || res.ReturnedBytes > maxQueryBytes || len(res.Rows) != 0 {
		t.Fatalf("byte truncation = %+v", res)
	}
}

func TestUnregisterAudit(t *testing.T) {
	h := newHarness(t)
	sink := captureAudit(t)
	h.register(t)
	if err := h.module.Unregister(context.Background(), "app"); err != nil {
		t.Fatalf("unregister: %v", err)
	}
	if !sink.has("database.unregister") {
		t.Fatalf("audit events = %+v", sink.events)
	}
	list, err := h.module.List(context.Background())
	if err != nil || list.Count != 0 {
		t.Fatalf("list after unregister = %+v, %v", list, err)
	}
}

func TestHTTP(t *testing.T) {
	h := newHarness(t)
	srv := httptest.NewServer(h.module.HTTP())
	defer srv.Close()
	post := func(path, body string) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("post %s: %v", path, err)
		}
		return resp
	}
	resp := post("/databases", `{"id":"app","engine":"sqlite","sqlite_path":`+quoteJSON(h.target)+`}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("register status = %d", resp.StatusCode)
	}
	resp.Body.Close()
	resp = post("/databases/app/query", `{"sql":"SELECT 1"}`)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("disabled query status = %d", resp.StatusCode)
	}
	resp.Body.Close()
	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/databases/app/query-enabled", strings.NewReader(`{"enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("enable status = %v %v", resp, err)
	}
	resp.Body.Close()
	resp = post("/databases/app/query", `{"sql":"SELECT 1 AS ok"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("query status = %d", resp.StatusCode)
	}
	resp.Body.Close()
}

func quoteJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
