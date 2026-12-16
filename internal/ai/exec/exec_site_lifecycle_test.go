package exec

// Site lifecycle tools (P0 WS-C) against the agent routes: method, path,
// query, body, preconditions and the approval tool/risk each write spends.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"saopanel/internal/ai/agentlink"
)

func assertLifecycleCall(t *testing.T, c call, method, path, query string) {
	t.Helper()
	if c.method != method || c.path != path || c.query != query {
		t.Fatalf("call = %s %s?%s, want %s %s?%s", c.method, c.path, c.query, method, path, query)
	}
}

func assertLifecycleApproval(t *testing.T, c call, tool, risk string) {
	t.Helper()
	if c.approval == nil || c.approval.Tool != tool || c.approval.Risk != risk {
		t.Fatalf("approval = %+v, want %s/%s", c.approval, tool, risk)
	}
}

func assertJSONBody(t *testing.T, c call, want string) {
	t.Helper()
	var got, exp any
	if err := json.Unmarshal(c.body, &got); err != nil {
		t.Fatalf("body = %s (%v)", c.body, err)
	}
	if err := json.Unmarshal([]byte(want), &exp); err != nil {
		t.Fatalf("want body %q: %v", want, err)
	}
	if !reflect.DeepEqual(got, exp) {
		t.Fatalf("body = %s, want %s", c.body, want)
	}
}

func queryConfirm(id string) string { return url.Values{"confirm": {id}}.Encode() }

func TestSiteLifecycleReadsMapToRoutes(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	cases := []struct{ name, args, path, query string }{
		{"site.trash.list", `{}`, "/v1/sites/trash", ""},
		{"site.backups", `{"id":"shop"}`, "/v1/sites/shop/backups", ""},
		{"site.backup.get", `{"id":"shop","backup_id":"bak_1"}`, "/v1/sites/shop/backups/bak_1", ""},
		{"site.versions", `{"id":"shop","limit":20}`, "/v1/sites/shop/versions", "limit=20"},
		{"site.version.get", `{"id":"shop","version":2}`, "/v1/sites/shop/versions/2", ""},
		{"site.cert.get", `{"id":"shop"}`, "/v1/sites/shop/certificates", ""},
		{"site.databases", `{"id":"shop"}`, "/v1/sites/shop/databases", ""},
	}
	for _, tc := range cases {
		before := len(l.calls)
		if _, err := ts.invoke(t, tc.name, tc.args); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if len(l.calls) != before+1 {
			t.Fatalf("%s made %d calls", tc.name, len(l.calls)-before)
		}
		c := l.last()
		assertLifecycleCall(t, c, http.MethodGet, tc.path, tc.query)
		if c.approval != nil || len(c.body) != 0 {
			t.Fatalf("%s read sent approval/body: %+v body=%s", tc.name, c.approval, c.body)
		}
	}
}

func TestSiteTrashCertAndBindingWrites(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	if _, err := ts.invoke(t, "site.restore", `{"trash_id":"trash_1"}`); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	assertLifecycleCall(t, c, http.MethodPost, "/v1/sites/trash/trash_1/restore", "")
	assertLifecycleApproval(t, c, "sites.restore", "write")
	assertJSONBody(t, c, `{}`)
	if _, err := ts.invoke(t, "site.purge", `{"trash_id":"trash_1"}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	assertLifecycleCall(t, c, http.MethodDelete, "/v1/sites/trash/trash_1", "")
	assertLifecycleApproval(t, c, "sites.delete", "destructive")
	assertJSONBody(t, c, `{"confirm":"trash_1"}`)
	if _, err := ts.invoke(t, "site.cert.delete", `{"id":"shop"}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	assertLifecycleCall(t, c, http.MethodDelete, "/v1/sites/shop/certificates", "")
	assertLifecycleApproval(t, c, "sites.certificate", "write")
	if _, err := ts.invoke(t, "site.database.bind",
		`{"id":"shop","database_id":"pg-main:app","server_id":"pg-main","purpose":"blog"}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	assertLifecycleCall(t, c, http.MethodPost, "/v1/sites/shop/databases", "")
	assertLifecycleApproval(t, c, "sites.database", "write")
	assertJSONBody(t, c, `{"database_id":"pg-main:app","server_id":"pg-main","purpose":"blog"}`)
	if _, err := ts.invoke(t, "site.database.unbind", `{"id":"shop","database_id":"pg-main:app"}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	assertLifecycleCall(t, c, http.MethodDelete, "/v1/sites/shop/databases/pg-main:app",
		queryConfirm("pg-main:app"))
	assertLifecycleApproval(t, c, "sites.database.delete", "destructive")
}

func TestSiteBackupWritesMapToRoutes(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	if _, err := ts.invoke(t, "site.backup.create", `{"id":"shop","include_db":true}`); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	assertLifecycleCall(t, c, http.MethodPost, "/v1/sites/shop/backups", "")
	assertLifecycleApproval(t, c, "sites.backup", "write")
	assertJSONBody(t, c, `{"include_db":true}`)
	if _, err := ts.invoke(t, "site.backup.create", `{"id":"shop"}`); err != nil {
		t.Fatal(err)
	}
	assertJSONBody(t, l.last(), `{}`)
	if _, err := ts.invoke(t, "site.backup.restore", `{"id":"shop","backup_id":"bak_1"}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	assertLifecycleCall(t, c, http.MethodPost, "/v1/sites/shop/backups/bak_1/restore", "")
	assertLifecycleApproval(t, c, "sites.backup.restore", "destructive")
	assertJSONBody(t, c, `{"confirm":"bak_1"}`)
	if _, err := ts.invoke(t, "site.backup.delete", `{"id":"shop","backup_id":"bak_1"}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	assertLifecycleCall(t, c, http.MethodDelete, "/v1/sites/shop/backups/bak_1", "")
	assertLifecycleApproval(t, c, "sites.backup.delete", "write")
	if c.header.Get("If-Match") != "" {
		t.Fatalf("backup delete sent If-Match %q", c.header.Get("If-Match"))
	}
	assertJSONBody(t, c, `{"confirm":"bak_1"}`)
	if _, err := ts.invoke(t, "site.backup.clone",
		`{"id":"shop","backup_id":"bak_1","new_site_id":"shop-copy","name":"Copy","domains":["copy.example.com"],"root":"/srv/www/shop-copy"}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	assertLifecycleCall(t, c, http.MethodPost, "/v1/sites/shop/backups/bak_1/clone", "")
	assertLifecycleApproval(t, c, "sites.backup.clone", "write")
	assertJSONBody(t, c, `{"id":"shop-copy","name":"Copy","domains":["copy.example.com"],"root":"/srv/www/shop-copy"}`)
	if got := ts["site.backup.clone"].PathParams; !reflect.DeepEqual(got, []string{"root"}) {
		t.Fatalf("clone PathParams = %v", got)
	}
}

func TestSiteDeleteAndVersionedWritesFetchVersion(t *testing.T) {
	l := &fakeLink{reply: func(c call) agentlink.Response {
		return agentlink.Response{Status: http.StatusOK, Body: []byte(`{"ok":true,"data":{"id":"shop","version":3}}`)}
	}}
	ts := newToolset(t, l)
	if _, err := ts.invoke(t, "site.delete", `{"id":"shop"}`); err != nil {
		t.Fatal(err)
	}
	if len(l.calls) < 2 {
		t.Fatalf("delete made %d calls, want GET + DELETE", len(l.calls))
	}
	pre, del := l.calls[len(l.calls)-2], l.last()
	assertLifecycleCall(t, pre, http.MethodGet, "/v1/sites/shop", "")
	assertLifecycleCall(t, del, http.MethodDelete, "/v1/sites/shop", "")
	assertLifecycleApproval(t, del, "sites.delete", "destructive")
	assertJSONBody(t, del, `{"confirm":"shop","expected_version":3}`)
	if _, err := ts.invoke(t, "site.version.restore", `{"id":"shop","version":2}`); err != nil {
		t.Fatal(err)
	}
	pre, post := l.calls[len(l.calls)-2], l.last()
	assertLifecycleCall(t, pre, http.MethodGet, "/v1/sites/shop", "")
	assertLifecycleCall(t, post, http.MethodPost, "/v1/sites/shop/versions/2/restore", "")
	assertLifecycleApproval(t, post, "sites.restore", "write")
	assertJSONBody(t, post, `{"expected_version":3}`)
	if _, err := ts.invoke(t, "site.settings", `{"id":"shop","force_https":true,"hsts":false}`); err != nil {
		t.Fatal(err)
	}
	pre, put := l.calls[len(l.calls)-2], l.last()
	assertLifecycleCall(t, pre, http.MethodGet, "/v1/sites/shop", "")
	assertLifecycleCall(t, put, http.MethodPut, "/v1/sites/shop/certificates/settings", "")
	assertLifecycleApproval(t, put, "sites.update", "write")
	assertJSONBody(t, put, `{"force_https":true,"hsts":false,"expected_version":3}`)
}

func TestSiteLifecycleArgsRejectInvalidBeforeNode(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	bad := []struct{ name, args string }{
		{"site.trash.list", `{"extra":1}`},
		{"site.delete", `{}`},
		{"site.delete", `{"id":"../x"}`},
		{"site.delete", `{"id":"example.com"}`},
		{"site.delete", `{"id":"shop","extra":1}`},
		{"site.restore", `{"trash_id":".."}`},
		{"site.restore", `{"trash_id":"trash/1"}`},
		{"site.purge", `{}`},
		{"site.backups", `{"id":""}`},
		{"site.backup.get", `{"id":"shop"}`},
		{"site.backup.get", `{"id":"shop","backup_id":"../x"}`},
		{"site.backup.create", `{"id":"shop","extra":1}`},
		{"site.backup.restore", `{"id":"shop","backup_id":"a/b"}`},
		{"site.backup.delete", `{}`},
		{"site.backup.clone", `{"id":"shop","backup_id":"bak_1"}`},
		{"site.backup.clone", `{"id":"shop","backup_id":"bak_1","new_site_id":"copy","root":"www/x"}`},
		{"site.backup.clone", `{"id":"shop","backup_id":"../x","new_site_id":"copy"}`},
		{"site.versions", `{"id":"shop","limit":0}`},
		{"site.versions", `{"id":"shop","limit":501}`},
		{"site.version.get", `{"id":"shop","version":0}`},
		{"site.version.restore", `{"id":"shop","version":0}`},
		{"site.cert.get", `{"id":"shop.example.com"}`},
		{"site.cert.delete", `{}`},
		{"site.settings", `{"id":"shop"}`},
		{"site.database.bind", `{"id":"shop","database_id":"db_1"}`},
		{"site.database.bind", `{"id":"shop","server_id":"pg","database_id":"../x"}`},
		{"site.database.unbind", `{"id":"shop","database_id":".."}`},
	}
	for _, tc := range bad {
		before := len(l.calls)
		_, err := ts.invoke(t, tc.name, tc.args)
		if err == nil || !strings.Contains(err.Error(), "args_invalid") {
			t.Fatalf("%s %s = %v, want args_invalid", tc.name, tc.args, err)
		}
		if len(l.calls) != before {
			t.Fatalf("%s %s reached the node", tc.name, tc.args)
		}
	}
}
