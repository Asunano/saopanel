package exec

// The write-side file tools against the agent's routes: raw PUT body,
// If-None-Match create guard, If-Match overwrite precondition, and mkdir.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"saopanel/internal/ai/agentlink"
)

func TestFilesWriteCreateSendsIfNoneMatchAndRawContent(t *testing.T) {
	const target = "/opt/saopanel/www/shop/index.html"
	const content = "<h1>hello</h1>\n"
	l := &fakeLink{reply: func(c call) agentlink.Response {
		return agentlink.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"path":"` + target + `","etag":"\"file:new\""}}`)}
	}}
	ts := newToolset(t, l)
	raw, _ := json.Marshal(map[string]any{"path": target, "content": content})
	if _, err := ts.invoke(t, "files.write", string(raw)); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodPut || c.path != "/v1/files/content" ||
		c.query != "path="+url.QueryEscape(target) {
		t.Fatalf("write call = %s %s?%s", c.method, c.path, c.query)
	}
	if got := c.header.Get("If-None-Match"); got != "*" {
		t.Fatalf("If-None-Match = %q, want *", got)
	}
	if got := c.header.Get("If-Match"); got != "" {
		t.Fatalf("create sent If-Match %q", got)
	}
	if string(c.body) != content {
		t.Fatalf("body = %q, want raw content %q", c.body, content)
	}
	if c.approval == nil || c.approval.Tool != "files.write" || c.approval.Risk != "write" {
		t.Fatalf("approval = %+v", c.approval)
	}
}

func TestFilesWriteOverwriteStatsThenPutsIfMatch(t *testing.T) {
	const target = "/opt/saopanel/www/shop/index.html"
	l := &fakeLink{reply: func(c call) agentlink.Response {
		if c.method == http.MethodGet && c.path == "/v1/files/stat" {
			return agentlink.Response{Status: http.StatusOK,
				Body: []byte(`{"ok":true,"data":{"path":"` + target + `","etag":"\"file:old\""}}`)}
		}
		return agentlink.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"path":"` + target + `","etag":"\"file:new\""}}`)}
	}}
	ts := newToolset(t, l)
	raw, _ := json.Marshal(map[string]any{"path": target, "content": "v2", "overwrite": true})
	if _, err := ts.invoke(t, "files.write", string(raw)); err != nil {
		t.Fatal(err)
	}
	if len(l.calls) != 2 {
		t.Fatalf("calls = %d, want stat+put", len(l.calls))
	}
	stat, put := l.calls[0], l.calls[1]
	if stat.method != http.MethodGet || stat.path != "/v1/files/stat" ||
		stat.query != "path="+url.QueryEscape(target) || stat.approval != nil {
		t.Fatalf("stat call = %+v", stat)
	}
	if put.method != http.MethodPut || put.path != "/v1/files/content" ||
		put.query != "path="+url.QueryEscape(target) {
		t.Fatalf("put call = %+v", put)
	}
	if got := put.header.Get("If-Match"); got != `"file:old"` {
		t.Fatalf("If-Match = %q, want old etag", got)
	}
	if got := put.header.Get("If-None-Match"); got != "" {
		t.Fatalf("overwrite sent If-None-Match %q", got)
	}
	if string(put.body) != "v2" {
		t.Fatalf("put body = %q", put.body)
	}
	if put.approval == nil || put.approval.Tool != "files.write" || put.approval.Risk != "write" {
		t.Fatalf("put approval = %+v", put.approval)
	}
}

func TestFilesWriteOverwriteCreatesWhenStatMissing(t *testing.T) {
	const target = "/opt/saopanel/www/shop/new.html"
	l := &fakeLink{reply: func(c call) agentlink.Response {
		if c.method == http.MethodGet {
			return agentlink.Response{Status: http.StatusNotFound,
				Body: []byte(`{"ok":false,"error":{"code":"path_not_found","message":"path does not exist"}}`)}
		}
		return agentlink.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"path":"` + target + `","etag":"\"file:new\""}}`)}
	}}
	ts := newToolset(t, l)
	raw, _ := json.Marshal(map[string]any{"path": target, "content": "fresh", "overwrite": true})
	if _, err := ts.invoke(t, "files.write", string(raw)); err != nil {
		t.Fatal(err)
	}
	if len(l.calls) != 2 {
		t.Fatalf("calls = %d, want stat+put", len(l.calls))
	}
	put := l.calls[1]
	if got := put.header.Get("If-None-Match"); got != "*" {
		t.Fatalf("create fallback If-None-Match = %q, want *", got)
	}
	if got := put.header.Get("If-Match"); got != "" {
		t.Fatalf("create fallback sent If-Match %q", got)
	}
	if string(put.body) != "fresh" {
		t.Fatalf("put body = %q", put.body)
	}
}

func TestFilesWriteOverwriteStopsOnStatError(t *testing.T) {
	l := &fakeLink{reply: func(c call) agentlink.Response {
		return agentlink.Response{Status: http.StatusForbidden,
			Body: []byte(`{"ok":false,"error":{"code":"path_denied","message":"path cannot be read"}}`)}
	}}
	ts := newToolset(t, l)
	raw, _ := json.Marshal(map[string]any{
		"path": "/opt/saopanel/www/shop/index.html", "content": "x", "overwrite": true,
	})
	_, err := ts.invoke(t, "files.write", string(raw))
	if err == nil || !strings.Contains(err.Error(), "path_denied") {
		t.Fatalf("stat error = %v", err)
	}
	if len(l.calls) != 1 {
		t.Fatalf("calls = %d, want only the stat read", len(l.calls))
	}
}

func TestFilesWriteContentBoundsAndEmptyContent(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	const target = "/opt/saopanel/www/shop/empty"
	raw, _ := json.Marshal(map[string]any{"path": target, "content": ""})
	if _, err := ts.invoke(t, "files.write", string(raw)); err != nil {
		t.Fatalf("empty content: %v", err)
	}
	if c := l.last(); len(c.body) != 0 || c.header.Get("If-None-Match") != "*" {
		t.Fatalf("empty write = %+v", c)
	}

	before := len(l.calls)
	if _, err := ts.invoke(t, "files.write", `{"path":"`+target+`"}`); err == nil ||
		!strings.Contains(err.Error(), "args_invalid") {
		t.Fatalf("missing content = %v", err)
	}
	big, _ := json.Marshal(map[string]any{
		"path": target, "content": strings.Repeat("a", maxFileWriteContent+1),
	})
	if _, err := ts.invoke(t, "files.write", string(big)); err == nil ||
		!strings.Contains(err.Error(), "args_invalid") {
		t.Fatalf("oversize content = %v", err)
	}
	if len(l.calls) != before {
		t.Fatalf("rejected writes reached the node: %+v", l.calls[before:])
	}
}

func TestFilesMkdirMapsToDirectoriesRoute(t *testing.T) {
	l := &fakeLink{reply: func(c call) agentlink.Response {
		return agentlink.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"path":"/opt/saopanel/www/shop/assets","snapshot_id":"s1"}}`)}
	}}
	ts := newToolset(t, l)
	if _, err := ts.invoke(t, "files.mkdir", `{"path":"/opt/saopanel/www/shop/assets"}`); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodPost || c.path != "/v1/files/directories" || c.query != "" {
		t.Fatalf("mkdir call = %s %s?%s", c.method, c.path, c.query)
	}
	var body map[string]string
	if err := json.Unmarshal(c.body, &body); err != nil ||
		body["path"] != "/opt/saopanel/www/shop/assets" {
		t.Fatalf("mkdir body = %s err=%v", c.body, err)
	}
	if c.approval == nil || c.approval.Tool != "files.mkdir" || c.approval.Risk != "write" {
		t.Fatalf("mkdir approval = %+v", c.approval)
	}
}
