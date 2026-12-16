package exec

// P1 file metadata and single-path tools: route, approval, risk and argument
// validation against the agent's file surface.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"saopanel/internal/ai/agentlink"
	"saopanel/pkg/tool"
)

// requireArgsInvalid asserts the tool rejects before any node call is made.
func requireArgsInvalid(t *testing.T, ts toolset, l *fakeLink, name, args string) {
	t.Helper()
	before := len(l.calls)
	_, err := ts.invoke(t, name, args)
	if err == nil || !strings.Contains(err.Error(), "args_invalid") {
		t.Fatalf("%s %s err = %v, want args_invalid", name, args, err)
	}
	if len(l.calls) != before {
		t.Fatalf("%s rejected args reached the node: %+v", name, l.calls[before:])
	}
}

func TestFilesSearchStatPropertiesMapToRoutes(t *testing.T) {
	const root = "/opt/saopanel/www/shop"
	const target = "/opt/saopanel/www/shop/a b.html"
	l := &fakeLink{reply: func(c call) agentlink.Response {
		return agentlink.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"marker":"p1-read"}}`)}
	}}
	ts := newToolset(t, l)
	cases := []struct{ name, args, path, query string }{
		{"files.search", fmt.Sprintf(`{"root":%q,"query":"a b","limit":50}`, root),
			"/v1/files/search", "root=" + url.QueryEscape(root) + "&q=" + url.QueryEscape("a b") + "&limit=50"},
		{"files.search", fmt.Sprintf(`{"root":%q,"query":"a"}`, root),
			"/v1/files/search", "root=" + url.QueryEscape(root) + "&q=a"},
		{"files.stat", fmt.Sprintf(`{"path":%q}`, target),
			"/v1/files/stat", "path=" + url.QueryEscape(target)},
		{"files.properties", fmt.Sprintf(`{"path":%q}`, target),
			"/v1/files/properties", "path=" + url.QueryEscape(target)},
	}
	for _, tc := range cases {
		tl := ts[tc.name]
		if tl.Risk != tool.RiskRead || !tl.Idempotent {
			t.Fatalf("%s risk=%v idempotent=%v, want read/idempotent", tc.name, tl.Risk, tl.Idempotent)
		}
		v, err := ts.invoke(t, tc.name, tc.args)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if raw, ok := v.(json.RawMessage); !ok || !strings.Contains(string(raw), `"marker":"p1-read"`) {
			t.Fatalf("%s result = %#v", tc.name, v)
		}
		c := l.last()
		if c.method != http.MethodGet || c.path != tc.path || c.query != tc.query {
			t.Fatalf("%s call = %s %s?%s, want GET %s?%s",
				tc.name, c.method, c.path, c.query, tc.path, tc.query)
		}
		if len(c.body) != 0 || c.approval != nil {
			t.Fatalf("%s body/approval = %s/%+v, want none", tc.name, c.body, c.approval)
		}
		if len(c.header) != 0 {
			t.Fatalf("%s sent headers: %+v", tc.name, c.header)
		}
	}
}

func TestFilesTouchChmodChownMapToRoutes(t *testing.T) {
	const target = "/opt/saopanel/www/shop/a.html"
	l := &fakeLink{reply: func(c call) agentlink.Response {
		return agentlink.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"marker":"p1-write"}}`)}
	}}
	ts := newToolset(t, l)
	cases := []struct {
		name, args, route string
		body              map[string]string
	}{
		{"files.touch", fmt.Sprintf(`{"path":%q}`, target), "/v1/files/touch",
			map[string]string{"path": target}},
		{"files.chmod", fmt.Sprintf(`{"path":%q,"mode":"0644"}`, target), "/v1/files/chmod",
			map[string]string{"path": target, "mode": "0644"}},
		{"files.chmod", fmt.Sprintf(`{"path":%q,"mode":"755"}`, target), "/v1/files/chmod",
			map[string]string{"path": target, "mode": "755"}},
		{"files.chown", fmt.Sprintf(`{"path":%q,"user":"www-php","group":"www-php"}`, target), "/v1/files/chown",
			map[string]string{"path": target, "user": "www-php", "group": "www-php"}},
		{"files.chown", fmt.Sprintf(`{"path":%q,"user":"www-php"}`, target), "/v1/files/chown",
			map[string]string{"path": target, "user": "www-php", "group": ""}},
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
		var body map[string]string
		if err := json.Unmarshal(c.body, &body); err != nil || !reflect.DeepEqual(body, tc.body) {
			t.Fatalf("%s body = %s, want %v (err=%v)", tc.name, c.body, tc.body, err)
		}
		if c.approval == nil || c.approval.Tool != tc.name || c.approval.Risk != "write" {
			t.Fatalf("%s approval = %+v", tc.name, c.approval)
		}
		if c.header.Get("Content-Type") != "application/json" ||
			c.header.Get("If-Match") != "" || c.header.Get("If-None-Match") != "" {
			t.Fatalf("%s headers = %+v", tc.name, c.header)
		}
	}
}

func TestFilesTrashPurgeMapsToRoute(t *testing.T) {
	l := &fakeLink{reply: func(c call) agentlink.Response {
		return agentlink.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"purged":true,"removed":1}}`)}
	}}
	ts := newToolset(t, l)
	tl := ts["files.trash.purge"]
	if tl.Risk != tool.RiskDestructive || len(tl.PathParams) != 0 {
		t.Fatalf("trash purge risk=%v pathParams=%v, want destructive/none", tl.Risk, tl.PathParams)
	}
	if _, err := ts.invoke(t, "files.trash.purge", `{"id":"tr-1"}`); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodPost || c.path != "/v1/files/trash/purge" || c.query != "" {
		t.Fatalf("purge call = %s %s?%s", c.method, c.path, c.query)
	}
	var body map[string]string
	if err := json.Unmarshal(c.body, &body); err != nil || len(body) != 1 || body["id"] != "tr-1" {
		t.Fatalf("purge body = %s err=%v", c.body, err)
	}
	if c.approval == nil || c.approval.Tool != "files.trash.purge" || c.approval.Risk != "write" {
		t.Fatalf("purge approval = %+v", c.approval)
	}
	if c.header.Get("If-Match") != "" || c.header.Get("If-None-Match") != "" {
		t.Fatalf("purge sent precondition headers: %+v", c.header)
	}
}

func TestFilesSearchRejectsInvalidArgs(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	longQuery := strings.Repeat("a", maxFileSearchQuery+1)
	cases := []string{
		`{"root":"relative/path","query":"a"}`,
		`{"query":"a"}`,
		`{"root":"/opt/saopanel/www"}`,
		`{"root":"/opt/saopanel/www","query":"   "}`,
		fmt.Sprintf(`{"root":"/opt/saopanel/www","query":%q}`, longQuery),
		`{"root":"/opt/saopanel/www","query":"a","limit":-1}`,
		`{"root":"/opt/saopanel/www","query":"a","limit":1001}`,
		`{"root":"/opt/saopanel/www","query":"a","extra":1}`,
	}
	for _, args := range cases {
		requireArgsInvalid(t, ts, l, "files.search", args)
	}
}

func TestFilesSinglePathToolsRejectInvalidArgs(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	cases := []struct{ name, args string }{
		{"files.stat", `{"path":"relative"}`},
		{"files.stat", `{}`},
		{"files.stat", `{"path":"/opt/saopanel/www/a","extra":1}`},
		{"files.properties", `{"path":"relative"}`},
		{"files.properties", `{"path":"/opt/saopanel/www/a","extra":1}`},
		{"files.touch", `{"path":"relative"}`},
		{"files.touch", `{"path":"/opt/saopanel/www/a","extra":1}`},
		{"files.chmod", `{"path":"/opt/saopanel/www/a"}`},
		{"files.chmod", `{"path":"relative","mode":"0644"}`},
		{"files.chown", `{"path":"/opt/saopanel/www/a"}`},
		{"files.chown", `{"path":"/opt/saopanel/www/a","user":" ","group":""}`},
		{"files.chown", `{"path":"relative","user":"www-php","group":"www-php"}`},
		{"files.chown", `{"path":"/opt/saopanel/www/a","user":"bad/user","group":"www-php"}`},
	}
	for _, tc := range cases {
		requireArgsInvalid(t, ts, l, tc.name, tc.args)
	}
}

func TestFilesChmodRejectsInvalidModes(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	for _, mode := range []string{"", "64", "75555", "0888", "abc", "-1", "12 3"} {
		args := fmt.Sprintf(`{"path":"/opt/saopanel/www/a","mode":%q}`, mode)
		requireArgsInvalid(t, ts, l, "files.chmod", args)
	}
}

func TestFilesTrashPurgeRejectsInvalidIDs(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	longID := strings.Repeat("t", maxTrashIDBytes+1)
	cases := []string{
		`{}`,
		`{"id":""}`,
		`{"id":"   "}`,
		`{"id":"a/b"}`,
		`{"id":"a b"}`,
		fmt.Sprintf(`{"id":%q}`, longID),
		`{"id":"tr-1","extra":1}`,
	}
	for _, args := range cases {
		requireArgsInvalid(t, ts, l, "files.trash.purge", args)
	}
}
