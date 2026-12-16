package exec

// Logs skill tools: route mapping, query encoding, approval classes and the
// argument bounds the agent handlers enforce.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func queryOf(t *testing.T, raw string) url.Values {
	t.Helper()
	v, err := url.ParseQuery(raw)
	if err != nil {
		t.Fatalf("query %q is not form-encoded: %v", raw, err)
	}
	return v
}

func requireQuery(t *testing.T, c call, want map[string]string) {
	t.Helper()
	got := queryOf(t, c.query)
	if len(got) != len(want) {
		t.Fatalf("query = %v, want %v", got, want)
	}
	for k, v := range want {
		if got.Get(k) != v {
			t.Fatalf("query[%s] = %q, want %q (all=%v)", k, got.Get(k), v, got)
		}
	}
}

func requireNoApproval(t *testing.T, c call) {
	t.Helper()
	if c.approval != nil {
		t.Fatalf("%s %s spent an approval: %+v", c.method, c.path, c.approval)
	}
}

func requireApproval(t *testing.T, c call, tool, risk string) {
	t.Helper()
	if c.approval == nil || c.approval.Tool != tool || c.approval.Risk != risk {
		t.Fatalf("%s %s approval = %+v, want %s/%s", c.method, c.path, c.approval, tool, risk)
	}
}

func decodeBody(t *testing.T, c call) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(c.body, &out); err != nil {
		t.Fatalf("%s %s body %q is not a JSON object: %v", c.method, c.path, c.body, err)
	}
	return out
}

func TestLogsReadToolsMapToRoutes(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	reads := []struct {
		tool, args, path string
		query            map[string]string
	}{
		{"logs.sources", `{}`, "/v1/logs/sources", nil},
		{"logs.tail", `{"source":"site:a.log","lines":5}`, "/v1/logs/tail",
			map[string]string{"source": "site:a.log", "lines": "5"}},
		{"logs.tail", `{"source":"site:a.log"}`, "/v1/logs/tail",
			map[string]string{"source": "site:a.log", "lines": "100"}},
		{"logs.query", `{"source":"site:a.log","grep":"err or","lines":20}`, "/v1/logs/query",
			map[string]string{"source": "site:a.log", "grep": "err or", "lines": "20"}},
		{"logs.summary", `{"source":"site:a.log","window":1048576}`, "/v1/logs/summary",
			map[string]string{"source": "site:a.log", "window": "1048576"}},
		{"logs.errors", `{"source":"site:a.log"}`, "/v1/logs/errors",
			map[string]string{"source": "site:a.log", "lines": "100"}},
		{"logs.audit", `{"event":"ai.tool_call","page":2,"size":50}`, "/v1/logs/audit",
			map[string]string{"event": "ai.tool_call", "page": "2", "size": "50"}},
		{"logs.lifecycle.get", `{}`, "/v1/logs/lifecycle", nil},
		{"logs.panel_backups.list", `{}`, "/v1/logs/panel-backups", nil},
	}
	for _, tc := range reads {
		if _, err := ts.invoke(t, tc.tool, tc.args); err != nil {
			t.Fatalf("%s: %v", tc.tool, err)
		}
		c := l.last()
		if c.method != http.MethodGet || c.path != tc.path {
			t.Fatalf("%s call = %s %s, want GET %s", tc.tool, c.method, c.path, tc.path)
		}
		requireQuery(t, c, tc.query)
		requireNoApproval(t, c)
	}
}

func TestLogsWriteToolsMapToRoutes(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	policy := `{"enabled":true,"dirs":["/var/log/app"],"max_size_mb":10,` +
		`"max_age_days":7,"keep_files":3,"compress":true,"schedule":"daily"}`
	if _, err := ts.invoke(t, "logs.lifecycle.write", policy); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodPut || c.path != "/v1/logs/lifecycle" {
		t.Fatalf("write call = %s %s", c.method, c.path)
	}
	requireApproval(t, c, "logs.lifecycle.write", "write")
	body := decodeBody(t, c)
	if body["enabled"] != true || body["max_size_mb"] != float64(10) ||
		body["keep_files"] != float64(3) || body["schedule"] != "daily" {
		t.Fatalf("lifecycle body = %v", body)
	}
	if dirs, ok := body["dirs"].([]any); !ok || len(dirs) != 1 || dirs[0] != "/var/log/app" {
		t.Fatalf("lifecycle dirs = %v", body["dirs"])
	}
	for _, tc := range []struct {
		tool, path, approvalTool string
	}{
		{"logs.lifecycle.run", "/v1/logs/lifecycle/run", "logs.lifecycle.run"},
		{"logs.panel_backup.run", "/v1/logs/panel-backups/run", "logs.panel_backup.run"},
	} {
		if _, err := ts.invoke(t, tc.tool, `{}`); err != nil {
			t.Fatalf("%s: %v", tc.tool, err)
		}
		call := l.last()
		if call.method != http.MethodPost || call.path != tc.path {
			t.Fatalf("%s call = %s %s", tc.tool, call.method, call.path)
		}
		requireApproval(t, call, tc.approvalTool, "write")
		if string(call.body) != "{}" {
			t.Fatalf("%s body = %s, want {}", tc.tool, call.body)
		}
	}
}

func TestLogsArgsAreBoundedAndStrict(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	bad := []struct{ tool, args string }{
		{"logs.tail", `{}`},
		{"logs.tail", `{"source":"site:a.log","lines":0}`},
		{"logs.tail", `{"source":"site:a.log","lines":2001}`},
		{"logs.tail", `{"source":"../etc/passwd"}`},
		{"logs.tail", `{"source":"site:a.log","extra":1}`},
		{"logs.query", `{"source":"site:a.log","lines":2001}`},
		{"logs.query", `{"source":"site:a.log","size":10}`},
		{"logs.summary", `{"source":"site:a.log","window":0}`},
		{"logs.summary", `{"source":"site:a.log","window":8388609}`},
		{"logs.audit", `{"page":0}`},
		{"logs.audit", `{"size":201}`},
		{"logs.sources", `{"extra":1}`},
		{"logs.lifecycle.run", `{"force":true}`},
		{"logs.panel_backup.run", `{"extra":1}`},
	}
	for _, tc := range bad {
		if _, err := ts.invoke(t, tc.tool, tc.args); err == nil ||
			!strings.Contains(err.Error(), "args_invalid") {
			t.Fatalf("%s %s = %v, want args_invalid", tc.tool, tc.args, err)
		}
	}
	if len(l.calls) != 0 {
		t.Fatalf("rejected logs args reached the node: %+v", l.calls)
	}
}

func TestLogsLifecyclePolicyValidation(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	base := map[string]any{
		"enabled": true, "dirs": []string{"/var/log/app"}, "max_size_mb": 10,
		"max_age_days": 7, "keep_files": 3, "compress": true, "schedule": "daily",
	}
	bad := []func(map[string]any){
		func(m map[string]any) { m["max_size_mb"] = 0 },
		func(m map[string]any) { m["max_size_mb"] = 1025 },
		func(m map[string]any) { m["max_age_days"] = 3651 },
		func(m map[string]any) { m["keep_files"] = 101 },
		func(m map[string]any) { m["schedule"] = "weekly" },
		func(m map[string]any) { m["dirs"] = []string{"relative/dir"} },
		func(m map[string]any) { m["extra"] = true },
	}
	for i, mutate := range bad {
		body := map[string]any{}
		for k, v := range base {
			body[k] = v
		}
		mutate(body)
		raw, _ := json.Marshal(body)
		if _, err := ts.invoke(t, "logs.lifecycle.write", string(raw)); err == nil ||
			!strings.Contains(err.Error(), "args_invalid") {
			t.Fatalf("bad lifecycle policy %d = %v, want args_invalid", i, err)
		}
	}
	if len(l.calls) != 0 {
		t.Fatalf("invalid lifecycle policy reached the node: %+v", l.calls)
	}
}
