package exec

// Appstore lifecycle tools (P0 WS-C) against the agent's /v1/apps routes.

import (
	"net/http"
	"strings"
	"testing"
)

func TestAppstoreLifecycleReadsMapToRoutes(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	for _, tc := range []struct{ name, args, path string }{
		{"appstore.installed", `{}`, "/v1/apps"},
		{"appstore.get", `{"id":"nginx"}`, "/v1/apps/nginx"},
	} {
		before := len(l.calls)
		if _, err := ts.invoke(t, tc.name, tc.args); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if len(l.calls) != before+1 {
			t.Fatalf("%s made %d calls", tc.name, len(l.calls)-before)
		}
		c := l.last()
		assertLifecycleCall(t, c, http.MethodGet, tc.path, "")
		if c.approval != nil || len(c.body) != 0 {
			t.Fatalf("%s read sent approval/body", tc.name)
		}
	}
}

func TestAppstoreUninstallMapsToRoute(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	if _, err := ts.invoke(t, "appstore.uninstall", `{"id":"nginx"}`); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	assertLifecycleCall(t, c, http.MethodPost, "/v1/apps/nginx/uninstall", "")
	assertLifecycleApproval(t, c, "apps.install", "write")
	assertJSONBody(t, c, `{"keep_data":true,"confirm":"nginx"}`)
	if _, err := ts.invoke(t, "appstore.uninstall", `{"id":"nginx","keep_data":false}`); err != nil {
		t.Fatal(err)
	}
	assertJSONBody(t, l.last(), `{"keep_data":false,"confirm":"nginx"}`)
	if got := ts["appstore.uninstall"].Risk; got.String() != "write" {
		t.Fatalf("uninstall risk = %s, want write", got)
	}
}

func TestAppstoreLifecycleActionsMapToRoutes(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	cases := []struct{ name, action, approval string }{
		{"appstore.start", "start", "apps.lifecycle"},
		{"appstore.stop", "stop", "apps.lifecycle"},
		{"appstore.restart", "reload", "apps.lifecycle"},
		{"appstore.upgrade", "upgrade", "apps.install"},
	}
	for _, tc := range cases {
		if _, err := ts.invoke(t, tc.name, `{"id":"nginx"}`); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		c := l.last()
		assertLifecycleCall(t, c, http.MethodPost, "/v1/apps/nginx/"+tc.action, "")
		assertLifecycleApproval(t, c, tc.approval, "write")
		assertJSONBody(t, c, `{}`)
	}
}

func TestAppstoreRefreshMapsToRoute(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	if _, err := ts.invoke(t, "appstore.refresh", `{}`); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	assertLifecycleCall(t, c, http.MethodPost, "/v1/apps/index/refresh", "")
	assertLifecycleApproval(t, c, "appstore.index", "write")
	assertJSONBody(t, c, `{}`)
}

func TestAppstoreLifecycleArgsRejectInvalidBeforeNode(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	bad := []struct{ name, args string }{
		{"appstore.installed", `{"extra":1}`},
		{"appstore.get", `{}`},
		{"appstore.get", `{"id":"../x"}`},
		{"appstore.uninstall", `{}`},
		{"appstore.uninstall", `{"id":"a/b"}`},
		{"appstore.uninstall", `{"id":"nginx","extra":1}`},
		{"appstore.start", `{"id":".."}`},
		{"appstore.stop", `{}`},
		{"appstore.restart", `{"id":"../x"}`},
		{"appstore.upgrade", `{"id":"nginx","extra":1}`},
		{"appstore.refresh", `{"extra":1}`},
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
