package exec

// P1 batch file tools: rename/copy/move/delete/permanent-delete route,
// approval, risk and argument validation against the agent's batch routes.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"testing"

	"saopanel/internal/ai/agentlink"
	"saopanel/pkg/tool"
)

func TestFilesRenameBatchMapsToRoute(t *testing.T) {
	const src = "/opt/saopanel/www/shop/旧 页面.html"
	const src2 = "/opt/saopanel/www/shop/a.txt"
	l := &fakeLink{reply: func(c call) agentlink.Response {
		return agentlink.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"items":[],"succeeded":2}}`)}
	}}
	ts := newToolset(t, l)
	if ts["files.rename.batch"].Risk != tool.RiskWrite {
		t.Fatalf("rename.batch risk = %v, want RiskWrite", ts["files.rename.batch"].Risk)
	}
	args := fmt.Sprintf(`{"items":[{"path":%q,"name":"新页面.html"},{"path":%q,"name":"b.txt"}]}`, src, src2)
	if _, err := ts.invoke(t, "files.rename.batch", args); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodPost || c.path != "/v1/files/rename" || c.query != "" {
		t.Fatalf("rename.batch call = %s %s?%s", c.method, c.path, c.query)
	}
	var body struct {
		Items []fileRenameItem `json:"items"`
	}
	if err := json.Unmarshal(c.body, &body); err != nil || len(body.Items) != 2 ||
		body.Items[0] != (fileRenameItem{Path: src, Name: "新页面.html"}) ||
		body.Items[1] != (fileRenameItem{Path: src2, Name: "b.txt"}) {
		t.Fatalf("rename.batch body = %s err=%v", c.body, err)
	}
	if c.approval == nil || c.approval.Tool != "files.rename" || c.approval.Risk != "write" {
		t.Fatalf("rename.batch approval = %+v", c.approval)
	}
	if c.header.Get("If-Match") != "" || c.header.Get("If-None-Match") != "" {
		t.Fatalf("rename.batch sent precondition headers: %+v", c.header)
	}
}

func TestFilesCopyMoveBatchMapToRoutes(t *testing.T) {
	l := &fakeLink{reply: func(c call) agentlink.Response {
		return agentlink.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"items":[],"succeeded":1}}`)}
	}}
	ts := newToolset(t, l)
	const src = "/opt/saopanel/www/shop/a.txt"
	const dest = "/opt/saopanel/www/shop/dest"
	cases := []struct {
		name, args, route, approval string
		wantBody                    map[string]any
	}{
		{"files.copy.batch",
			fmt.Sprintf(`{"paths":[%q],"dest":%q,"conflict":"overwrite"}`, src, dest),
			"/v1/files/copy", "files.copy",
			map[string]any{"paths": []any{src}, "dest": dest, "conflict": "overwrite"}},
		{"files.move.batch",
			fmt.Sprintf(`{"paths":[%q],"dest":%q}`, src, dest),
			"/v1/files/move", "files.move",
			map[string]any{"paths": []any{src}, "dest": dest}},
	}
	for _, tc := range cases {
		if ts[tc.name].Risk != tool.RiskWrite {
			t.Fatalf("%s risk = %v, want RiskWrite", tc.name, ts[tc.name].Risk)
		}
		if _, err := ts.invoke(t, tc.name, tc.args); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		c := l.last()
		if c.method != http.MethodPost || c.path != tc.route || c.query != "" {
			t.Fatalf("%s call = %s %s?%s", tc.name, c.method, c.path, c.query)
		}
		var body map[string]any
		if err := json.Unmarshal(c.body, &body); err != nil || !reflect.DeepEqual(body, tc.wantBody) {
			t.Fatalf("%s body = %s, want %v (err=%v)", tc.name, c.body, tc.wantBody, err)
		}
		if c.approval == nil || c.approval.Tool != tc.approval || c.approval.Risk != "write" {
			t.Fatalf("%s approval = %+v", tc.name, c.approval)
		}
		if c.header.Get("If-Match") != "" || c.header.Get("If-None-Match") != "" {
			t.Fatalf("%s sent precondition headers: %+v", tc.name, c.header)
		}
	}
}

func TestFilesDeleteBatchAndPermanentMapToRoutes(t *testing.T) {
	l := &fakeLink{reply: func(c call) agentlink.Response {
		return agentlink.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"items":[],"succeeded":1}}`)}
	}}
	ts := newToolset(t, l)
	const target = "/opt/saopanel/www/shop/a.txt"
	if ts["files.delete.batch"].Risk != tool.RiskWrite ||
		ts["files.delete.permanent"].Risk != tool.RiskDestructive {
		t.Fatalf("delete risk classes = %v/%v, want write/destructive",
			ts["files.delete.batch"].Risk, ts["files.delete.permanent"].Risk)
	}
	type deleteCase struct {
		name, args, risk string
		wantBody         map[string]any
	}
	cases := []deleteCase{
		{"files.delete.batch", fmt.Sprintf(`{"paths":[%q]}`, target), "write",
			map[string]any{"paths": []any{target}}},
		{"files.delete.permanent", fmt.Sprintf(`{"paths":[%q],"confirm":"DELETE"}`, target), "write",
			map[string]any{"paths": []any{target}, "permanent": true, "confirm": "DELETE"}},
	}
	for _, tc := range cases {
		if _, err := ts.invoke(t, tc.name, tc.args); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		c := l.last()
		if c.method != http.MethodPost || c.path != "/v1/files/delete" || c.query != "" {
			t.Fatalf("%s call = %s %s?%s", tc.name, c.method, c.path, c.query)
		}
		var body map[string]any
		if err := json.Unmarshal(c.body, &body); err != nil || !reflect.DeepEqual(body, tc.wantBody) {
			t.Fatalf("%s body = %s, want %v (err=%v)", tc.name, c.body, tc.wantBody, err)
		}
		if c.approval == nil || c.approval.Tool != "files.delete.batch" || c.approval.Risk != tc.risk {
			t.Fatalf("%s approval = %+v", tc.name, c.approval)
		}
		if c.header.Get("If-Match") != "" || c.header.Get("If-None-Match") != "" {
			t.Fatalf("%s sent precondition headers: %+v", tc.name, c.header)
		}
	}
}

func TestFilesRenameBatchRejectsInvalidArgs(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	cases := []string{
		`{}`,
		`{"items":[]}`,
		`{"items":[{"path":"relative/a","name":"b"}]}`,
		`{"items":[{"path":"/opt/saopanel/www/a","name":""}]}`,
		`{"items":[{"path":"/opt/saopanel/www/a","name":".."}]}`,
		`{"items":[{"path":"/opt/saopanel/www/a","name":"a/b"}]}`,
		`{"items":[{"path":"/opt/saopanel/www/a","name":"b","extra":1}]}`,
	}
	for _, args := range cases {
		requireArgsInvalid(t, ts, l, "files.rename.batch", args)
	}
}

func TestFilesBatchTransferRejectsInvalidArgs(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	cases := []struct{ name, args string }{
		{"files.copy.batch", `{"paths":[],"dest":"/opt/saopanel/www/dest"}`},
		{"files.copy.batch", `{"paths":["relative"],"dest":"/opt/saopanel/www/dest"}`},
		{"files.copy.batch", `{"paths":["/opt/saopanel/www/a"]}`},
		{"files.copy.batch", `{"paths":["/opt/saopanel/www/a"],"dest":"relative"}`},
		{"files.copy.batch", `{"paths":["/opt/saopanel/www/a"],"dest":"/opt/saopanel/www/dest","conflict":"replace"}`},
		{"files.copy.batch", `{"paths":["/opt/saopanel/www/a"],"dest":"/opt/saopanel/www/dest","extra":1}`},
		{"files.move.batch", `{"paths":[],"dest":"/opt/saopanel/www/dest"}`},
		{"files.move.batch", `{"paths":["/opt/saopanel/www/a"],"dest":"relative"}`},
		{"files.move.batch", `{"paths":["/opt/saopanel/www/a"],"dest":"/opt/saopanel/www/dest","conflict":"bogus"}`},
	}
	for _, tc := range cases {
		requireArgsInvalid(t, ts, l, tc.name, tc.args)
	}
}

func TestFilesDeleteBatchRejectsInvalidArgs(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	for _, tc := range []struct{ name, args string }{
		{"files.delete.batch", `{}`},
		{"files.delete.batch", `{"paths":[]}`},
		{"files.delete.batch", `{"paths":["relative"]}`},
		{"files.delete.batch", `{"paths":["/opt/saopanel/www/a"],"extra":1}`},
		{"files.delete.permanent", `{"paths":["/opt/saopanel/www/a"]}`},
		{"files.delete.permanent", `{"paths":["/opt/saopanel/www/a"],"confirm":""}`},
		{"files.delete.permanent", `{"paths":["/opt/saopanel/www/a"],"confirm":"delete"}`},
		{"files.delete.permanent", `{"paths":["/opt/saopanel/www/a"],"confirm":"DELETE "}`},
		{"files.delete.permanent", `{"paths":[],"confirm":"DELETE"}`},
		{"files.delete.permanent", `{"paths":["relative"],"confirm":"DELETE"}`},
		{"files.delete.permanent", `{"paths":["/opt/saopanel/www/a"],"confirm":"DELETE","extra":1}`},
	} {
		requireArgsInvalid(t, ts, l, tc.name, tc.args)
	}
}

func TestFilesBatchToolsRejectTooManyEntries(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	var paths []string
	var items []map[string]string
	for i := 0; i <= maxFileBatchPaths; i++ {
		paths = append(paths, "/opt/saopanel/www/a")
		items = append(items, map[string]string{"path": "/opt/saopanel/www/a", "name": "b"})
	}
	pathsJSON, err := json.Marshal(map[string]any{"paths": paths, "dest": "/opt/saopanel/www/dest"})
	if err != nil {
		t.Fatal(err)
	}
	itemsJSON, err := json.Marshal(map[string]any{"items": items})
	if err != nil {
		t.Fatal(err)
	}
	deleteJSON, err := json.Marshal(map[string]any{"paths": paths})
	if err != nil {
		t.Fatal(err)
	}
	requireArgsInvalid(t, ts, l, "files.copy.batch", string(pathsJSON))
	requireArgsInvalid(t, ts, l, "files.move.batch", string(pathsJSON))
	requireArgsInvalid(t, ts, l, "files.delete.batch", string(deleteJSON))
	requireArgsInvalid(t, ts, l, "files.rename.batch", string(itemsJSON))
	if len(l.calls) != 0 {
		t.Fatalf("oversized batches reached the node: %d calls", len(l.calls))
	}
}
