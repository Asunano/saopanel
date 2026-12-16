package exec

// File management tools: rename/move/copy, delete-to-trash, trash list and
// restore. Every call must hit the agreed agent route with the agreed approval
// tool, and no precondition header may leak into these routes.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"saopanel/internal/ai/agentlink"
	"saopanel/pkg/tool"
)

func TestFilesRenameMoveCopyMapToRoutes(t *testing.T) {
	const reply = `{"ok":true,"data":{"path":"/opt/saopanel/www/a","dest":"/opt/saopanel/www/b","snapshot_id":"s1"}}`
	l := &fakeLink{reply: func(c call) agentlink.Response {
		return agentlink.Response{Status: http.StatusOK, Body: []byte(reply)}
	}}
	ts := newToolset(t, l)
	for _, tc := range []struct{ name, route string }{
		{"files.rename", "/v1/files/rename"},
		{"files.move", "/v1/files/move"},
		{"files.copy", "/v1/files/copy"},
	} {
		if ts[tc.name].Risk != tool.RiskWrite {
			t.Fatalf("%s risk = %v, want RiskWrite", tc.name, ts[tc.name].Risk)
		}
		v, err := ts.invoke(t, tc.name,
			`{"path":"/opt/saopanel/www/a","dest":"/opt/saopanel/www/b"}`)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if raw, ok := v.(json.RawMessage); !ok || !strings.Contains(string(raw), `"snapshot_id":"s1"`) {
			t.Fatalf("%s result = %#v", tc.name, v)
		}
		c := l.last()
		if c.method != http.MethodPost || c.path != tc.route || c.query != "" {
			t.Fatalf("%s call = %s %s?%s", tc.name, c.method, c.path, c.query)
		}
		var body map[string]string
		if err := json.Unmarshal(c.body, &body); err != nil ||
			len(body) != 2 || body["path"] != "/opt/saopanel/www/a" ||
			body["dest"] != "/opt/saopanel/www/b" {
			t.Fatalf("%s body = %s err=%v", tc.name, c.body, err)
		}
		if c.approval == nil || c.approval.Tool != tc.name || c.approval.Risk != "write" {
			t.Fatalf("%s approval = %+v", tc.name, c.approval)
		}
		if c.header.Get("If-Match") != "" || c.header.Get("If-None-Match") != "" {
			t.Fatalf("%s sent precondition headers: %+v", tc.name, c.header)
		}
	}
}

func TestFilesPairToolsRejectInvalidArgs(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	cases := []struct{ name, args string }{
		{"files.rename", `{"path":"relative/a","dest":"/opt/saopanel/www/b"}`},
		{"files.move", `{"path":"/opt/saopanel/www/a","dest":"relative/b"}`},
		{"files.copy", `{"path":"/opt/saopanel/www/a","dest":"/opt/saopanel/www/a"}`},
		{"files.rename", `{"path":"/opt/saopanel/www/a","dest":"/opt/saopanel/www/a"}`},
		{"files.rename", `{"dest":"/opt/saopanel/www/b"}`},
		{"files.delete", `{"path":"relative/a"}`},
		{"files.delete", `{}`},
	}
	for _, tc := range cases {
		if _, err := ts.invoke(t, tc.name, tc.args); err == nil ||
			!strings.Contains(err.Error(), "args_invalid") {
			t.Fatalf("%s %s err = %v, want args_invalid", tc.name, tc.args, err)
		}
	}
	if len(l.calls) != 0 {
		t.Fatalf("rejected args reached the node: %+v", l.calls)
	}
}

func TestFilesDeleteSendsConfirmAndTrashApproval(t *testing.T) {
	const target = "/opt/saopanel/www/shop/旧 页面.html"
	l := &fakeLink{reply: func(c call) agentlink.Response {
		return agentlink.Response{Status: http.StatusOK, Body: []byte(
			`{"ok":true,"data":{"trash_id":"t1","original_path":"` + target +
				`","expires_at":"2026-12-22T00:00:00Z","bytes":12,"sha256":"abc","dir":false,"snapshot_id":"s1"}}`)}
	}}
	ts := newToolset(t, l)
	v, err := ts.invoke(t, "files.delete", fmt.Sprintf(`{"path":%q}`, target))
	if err != nil {
		t.Fatal(err)
	}
	if raw, ok := v.(json.RawMessage); !ok || !strings.Contains(string(raw), `"trash_id":"t1"`) {
		t.Fatalf("delete result = %#v", v)
	}
	c := l.last()
	if c.method != http.MethodDelete || c.path != "/v1/files" {
		t.Fatalf("delete call = %s %s?%s", c.method, c.path, c.query)
	}
	wantQuery := "path=" + url.QueryEscape(target) + "&confirm=" + url.QueryEscape("旧 页面.html")
	if c.query != wantQuery {
		t.Fatalf("delete query = %q, want %q", c.query, wantQuery)
	}
	if len(c.body) != 0 {
		t.Fatalf("delete body = %q, want empty", c.body)
	}
	if c.approval == nil || c.approval.Tool != "files.delete" || c.approval.Risk != "write" {
		t.Fatalf("delete approval = %+v", c.approval)
	}
	if c.header.Get("If-Match") != "" || c.header.Get("If-None-Match") != "" {
		t.Fatalf("delete sent precondition headers: %+v", c.header)
	}
}

func TestFilesTrashListIsReadOnlyAndReturnsData(t *testing.T) {
	const data = `{"entries":[{"id":"t1","original_path":"/opt/saopanel/www/a",` +
		`"deleted_at":"2026-12-01T00:00:00Z","expires_at":"2026-12-08T00:00:00Z",` +
		`"size":12,"dir":false,"sha256":"abc","actor":"ai"}],"keep_days":7,` +
		`"root":"/opt/saopanel/state/trash"}`
	l := &fakeLink{reply: func(c call) agentlink.Response {
		return agentlink.Response{Status: http.StatusOK, Body: []byte(`{"ok":true,"data":` + data + `}`)}
	}}
	ts := newToolset(t, l)
	tl := ts["files.trash.list"]
	if tl.Risk != tool.RiskRead || !tl.Idempotent {
		t.Fatalf("trash list risk=%v idempotent=%v, want read/idempotent", tl.Risk, tl.Idempotent)
	}
	v, err := ts.invoke(t, "files.trash.list", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodGet || c.path != "/v1/files/trash" || c.query != "" {
		t.Fatalf("trash list call = %s %s?%s", c.method, c.path, c.query)
	}
	if c.approval != nil {
		t.Fatalf("trash list approval = %+v, want none", c.approval)
	}
	if c.header.Get("If-Match") != "" || c.header.Get("If-None-Match") != "" {
		t.Fatalf("trash list sent precondition headers: %+v", c.header)
	}
	if raw, ok := v.(json.RawMessage); !ok || string(raw) != data {
		t.Fatalf("trash list data = %#v", v)
	}
}

func TestFilesTrashRestorePostsIDAndNeedsApproval(t *testing.T) {
	l := &fakeLink{reply: func(c call) agentlink.Response {
		return agentlink.Response{Status: http.StatusOK, Body: []byte(
			`{"ok":true,"data":{"path":"/opt/saopanel/www/a","trash_id":"tr-1","snapshot_id":"s1"}}`)}
	}}
	ts := newToolset(t, l)
	if ts["files.trash.restore"].Risk != tool.RiskWrite {
		t.Fatalf("restore risk = %v, want RiskWrite", ts["files.trash.restore"].Risk)
	}
	if _, err := ts.invoke(t, "files.trash.restore", `{"id":"tr-1"}`); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodPost || c.path != "/v1/files/trash/restore" || c.query != "" {
		t.Fatalf("restore call = %s %s?%s", c.method, c.path, c.query)
	}
	var body map[string]string
	if err := json.Unmarshal(c.body, &body); err != nil ||
		len(body) != 1 || body["id"] != "tr-1" {
		t.Fatalf("restore body = %s err=%v", c.body, err)
	}
	if c.approval == nil || c.approval.Tool != "files.trash.restore" || c.approval.Risk != "write" {
		t.Fatalf("restore approval = %+v", c.approval)
	}
	if c.header.Get("If-Match") != "" || c.header.Get("If-None-Match") != "" {
		t.Fatalf("restore sent precondition headers: %+v", c.header)
	}
	before := len(l.calls)
	for _, args := range []string{`{"id":""}`, `{"id":"   "}`, `{}`} {
		if _, err := ts.invoke(t, "files.trash.restore", args); err == nil ||
			!strings.Contains(err.Error(), "args_invalid") {
			t.Fatalf("restore %s err = %v, want args_invalid", args, err)
		}
	}
	if len(l.calls) != before {
		t.Fatalf("invalid restore ids reached the node: %+v", l.calls[before:])
	}
}
