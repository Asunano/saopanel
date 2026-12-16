package exec

// Database registry lifecycle tools (P0 WS-C): reads, creates, drops, accounts,
// grants, passwords and backups against the agent's /v1/database routes.

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/ai/agentlink"
)

func newDatabaseLifecycleLink() *fakeLink {
	return &fakeLink{reply: func(c call) agentlink.Response {
		switch {
		case c.method == http.MethodGet && c.path == "/v1/database/databases/pg-main:app":
			return agentlink.Response{Status: http.StatusOK,
				Body: []byte(`{"ok":true,"data":{"id":"pg-main:app","server_id":"pg-main"}}`)}
		case c.method == http.MethodGet && c.path == "/v1/database/servers/pg-main":
			return agentlink.Response{Status: http.StatusOK,
				Body: []byte(`{"ok":true,"data":{"id":"pg-main","resource_version":4}}`)}
		case c.method == http.MethodGet:
			return agentlink.Response{Status: http.StatusOK,
				Body: []byte(`{"ok":true,"data":{"items":[]}}`)}
		default:
			return agentlink.Response{Status: http.StatusOK,
				Body: []byte(`{"ok":true,"data":{"user":"appuser"}}`)}
		}
	}}
}

func TestDatabaseLifecycleReadsMapToRoutes(t *testing.T) {
	l := newDatabaseLifecycleLink()
	ts := newToolset(t, l)
	cases := []struct{ name, args, path, query string }{
		{"database.servers", `{}`, "/v1/database/servers", ""},
		{"database.server.get", `{"server_id":"pg-main"}`, "/v1/database/servers/pg-main", ""},
		{"database.databases", `{"server_id":"pg-main"}`, "/v1/database/servers/pg-main/databases", ""},
		{"database.users", `{"server_id":"pg-main","database":"app"}`, "/v1/database/servers/pg-main/users", "database=app"},
		{"database.grants", `{"server_id":"pg-main","user":"appuser","database":"app","host":"localhost"}`,
			"/v1/database/servers/pg-main/users/appuser/grants", "database=app&host=localhost"},
		{"database.backups", `{"database_id":"pg-main:app"}`, "/v1/database/databases/pg-main:app/backups", ""},
		{"database.backup.get", `{"backup_id":"bk_1"}`, "/v1/database/backups/bk_1", ""},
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

func TestDatabaseAccountWritesMapToRoutes(t *testing.T) {
	l := newDatabaseLifecycleLink()
	ts := newToolset(t, l)
	out, err := ts.invoke(t, "database.users.create",
		`{"server_id":"pg-main","user":"appuser","host":"localhost","password":"secretpass1","database":"app"}`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(fmt.Sprint(out), "secretpass1") {
		t.Fatalf("create result echoed password: %v", out)
	}
	c := l.last()
	assertLifecycleCall(t, c, http.MethodPost, "/v1/database/servers/pg-main/users", "")
	assertLifecycleApproval(t, c, "database.user", "write")
	assertJSONBody(t, c, `{"user":"appuser","host":"localhost","password":"secretpass1","database":"app"}`)
	if _, err := ts.invoke(t, "database.users.drop",
		`{"server_id":"pg-main","user":"appuser","host":"localhost"}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	assertLifecycleCall(t, c, http.MethodDelete, "/v1/database/servers/pg-main/users/appuser",
		"confirm=appuser&host=localhost")
	assertLifecycleApproval(t, c, "database.user.delete", "destructive")
	if _, err := ts.invoke(t, "database.grant",
		`{"server_id":"pg-main","user":"appuser","host":"localhost","database":"app","table":"posts","privileges":["SELECT","INSERT"]}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	assertLifecycleCall(t, c, http.MethodPost, "/v1/database/servers/pg-main/users/appuser/grants", "")
	assertLifecycleApproval(t, c, "database.grant", "write")
	assertJSONBody(t, c, `{"user":"appuser","host":"localhost","database":"app","table":"posts","privileges":["SELECT","INSERT"]}`)
	if _, err := ts.invoke(t, "database.grant.revoke",
		`{"server_id":"pg-main","user":"appuser","host":"localhost","database":"app","privileges":["SELECT"]}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	assertLifecycleCall(t, c, http.MethodDelete, "/v1/database/servers/pg-main/users/appuser/grants", "")
	assertLifecycleApproval(t, c, "database.grant.delete", "destructive")
	assertJSONBody(t, c, `{"user":"appuser","host":"localhost","database":"app","privileges":["SELECT"],"confirm":"appuser@app"}`)
}

func TestDatabasePasswordAndRegistryWrites(t *testing.T) {
	l := newDatabaseLifecycleLink()
	ts := newToolset(t, l)
	out, err := ts.invoke(t, "database.password.set",
		`{"server_id":"pg-main","user":"appuser","host":"localhost","password":"newsecret1"}`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(fmt.Sprint(out), "newsecret1") {
		t.Fatalf("password result echoed secret: %v", out)
	}
	c := l.last()
	assertLifecycleCall(t, c, http.MethodPut, "/v1/database/servers/pg-main/users/appuser/password", "")
	assertLifecycleApproval(t, c, "database.password", "destructive")
	assertJSONBody(t, c, `{"host":"localhost","password":"newsecret1","confirm":"appuser"}`)
	if _, err := ts.invoke(t, "database.create",
		`{"server_id":"pg-main","id":"pg-main:app","name":"app","charset":"utf8mb4","purpose":"site"}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	assertLifecycleCall(t, c, http.MethodPost, "/v1/database/servers/pg-main/databases", "")
	assertLifecycleApproval(t, c, "database.write", "write")
	assertJSONBody(t, c, `{"id":"pg-main:app","server_id":"pg-main","name":"app","charset":"utf8mb4","purpose":"site"}`)
	if _, err := ts.invoke(t, "database.backup.restore", `{"backup_id":"bk_1"}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	assertLifecycleCall(t, c, http.MethodPost, "/v1/database/backups/bk_1/restore", "")
	assertLifecycleApproval(t, c, "database.restore", "destructive")
	assertJSONBody(t, c, `{"confirm":"bk_1"}`)
	if _, err := ts.invoke(t, "database.backup.delete", `{"backup_id":"bk_1"}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	assertLifecycleCall(t, c, http.MethodDelete, "/v1/database/backups/bk_1", queryConfirm("bk_1"))
	assertLifecycleApproval(t, c, "database.backup.delete", "destructive")
	if len(c.body) != 0 {
		t.Fatalf("backup delete sent body %s", c.body)
	}
}

func TestDatabaseDropFetchesParentIfMatch(t *testing.T) {
	l := newDatabaseLifecycleLink()
	ts := newToolset(t, l)
	if _, err := ts.invoke(t, "database.drop", `{"database_id":"pg-main:app"}`); err != nil {
		t.Fatal(err)
	}
	if len(l.calls) != 3 {
		t.Fatalf("drop made %d calls, want GET database, GET server, DELETE", len(l.calls))
	}
	assertLifecycleCall(t, l.calls[0], http.MethodGet, "/v1/database/databases/pg-main:app", "")
	assertLifecycleCall(t, l.calls[1], http.MethodGet, "/v1/database/servers/pg-main", "")
	del := l.calls[2]
	assertLifecycleCall(t, del, http.MethodDelete, "/v1/database/databases/pg-main:app",
		queryConfirm("pg-main:app"))
	assertLifecycleApproval(t, del, "database.delete", "destructive")
	if got := del.header.Get("If-Match"); got != `"db:pg-main:4"` {
		t.Fatalf("drop If-Match = %q, want parent server ETag", got)
	}
}

func TestDatabaseLifecycleArgsRejectInvalidBeforeNode(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	bad := []struct{ name, args string }{
		{"database.servers", `{"extra":1}`},
		{"database.server.get", `{}`},
		{"database.server.get", `{"server_id":"../x"}`},
		{"database.databases", `{"server_id":"a/b"}`},
		{"database.users", `{"server_id":".."}`},
		{"database.grants", `{"server_id":"pg","user":"../x"}`},
		{"database.backups", `{}`},
		{"database.backups", `{"database_id":"../x"}`},
		{"database.backup.get", `{"backup_id":"a/b"}`},
		{"database.create", `{"server_id":"pg-main"}`},
		{"database.create", `{"server_id":"pg-main","name":"app","extra":1}`},
		{"database.drop", `{"database_id":".."}`},
		{"database.users.create", `{"server_id":"pg-main","user":"u"}`},
		{"database.users.create", `{"server_id":"pg-main","user":"u","password":"tiny"}`},
		{"database.users.create", `{"server_id":"pg-main","user":"u","password":"secretpass1","extra":1}`},
		{"database.users.drop", `{"server_id":"pg-main"}`},
		{"database.grant", `{"server_id":"pg-main","user":"u","database":"app","privileges":["DROP"]}`},
		{"database.grant", `{"server_id":"pg-main","user":"u","database":"app","privileges":[]}`},
		{"database.grant.revoke", `{"server_id":"pg-main","user":"u"}`},
		{"database.password.set", `{"server_id":"pg-main","user":"u","password":"tiny"}`},
		{"database.backup.restore", `{}`},
		{"database.backup.delete", `{"backup_id":"../x"}`},
	}
	for _, tc := range bad {
		before := len(l.calls)
		_, err := ts.invoke(t, tc.name, tc.args)
		if err == nil || !strings.Contains(err.Error(), "args_invalid") {
			t.Fatalf("%s %s = %v, want args_invalid", tc.name, tc.args, err)
		}
		if strings.Contains(err.Error(), "tiny") || strings.Contains(err.Error(), "secretpass1") {
			t.Fatalf("%s echoed password in error: %v", tc.name, err)
		}
		if len(l.calls) != before {
			t.Fatalf("%s %s reached the node", tc.name, tc.args)
		}
	}
}
