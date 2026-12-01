package site

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/auth"
	sitemodel "saopanel/internal/site"
	"saopanel/pkg/tool"
)

type opsToolCaller struct {
	dump      string
	readErr   error
	reload    json.RawMessage
	reloadErr error
	calls     []string
}

func (c *opsToolCaller) Call(_ context.Context, name string, _ json.RawMessage) (string, json.RawMessage, error) {
	c.calls = append(c.calls, name)
	switch name {
	case "site.read":
		if c.readErr != nil {
			return "n1", nil, c.readErr
		}
		raw, _ := json.Marshal(map[string]any{"ok": true, "dump": c.dump, "bin": "/usr/sbin/nginx"})
		return "n1", raw, nil
	case "site.reload":
		if c.reloadErr != nil {
			return "n1", nil, c.reloadErr
		}
		if len(c.reload) > 0 {
			return "n1", c.reload, nil
		}
		return "n1", json.RawMessage(`{"ok":true,"output":"test is successful"}`), nil
	default:
		return "n1", nil, errors.New("unexpected tool " + name)
	}
}

func newOpsToolModule(t *testing.T, c Caller, logDir string) (*Module, *fakeStore) {
	t.Helper()
	st := newFakeStore()
	m := New(Deps{
		Store:   st,
		ConfDir: "/site-conf",
		WebRoot: "/www",
		LogDir:  logDir,
		Logger:  testLogger(),
	})
	if c != nil {
		m.SetAgent(c)
	}
	return m, st
}

func seedOpsSite(t *testing.T, st *fakeStore) {
	t.Helper()
	_, err := st.Save(context.Background(), sitemodel.Site{
		ID: "blog", Domains: []string{"example.com"}, Listen: 80,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSiteConflictsToolReadsOtherVhost(t *testing.T) {
	caller := &opsToolCaller{dump: `# configuration file /etc/nginx/conf.d/legacy.conf:
server {
    listen 80;
    server_name example.com;
}
`}
	m, st := newOpsToolModule(t, caller, t.TempDir())
	seedOpsSite(t, st)

	out, err := callTool(t, m, "site.conflicts", map[string]any{"id": "blog"})
	if err != nil {
		t.Fatal(err)
	}
	res := out.(siteConflictResult)
	if !res.Nginx.OK || len(res.Conflicts) != 1 ||
		!strings.Contains(res.Conflicts[0], "example.com") {
		t.Fatalf("conflicts = %+v", res)
	}
	if _, err := callTool(t, m, "site.conflicts", map[string]any{"id": "missing"}); codeOf(err) != CodeSiteNotFound {
		t.Fatalf("missing site code = %q", codeOf(err))
	}
	if _, err := callTool(t, m, "site.conflicts", map[string]any{"id": "../x"}); codeOf(err) != "args_invalid" {
		t.Fatalf("bad id code = %q", codeOf(err))
	}
}

func TestSiteNginxTestToolPassesFailureWithoutDump(t *testing.T) {
	okCaller := &opsToolCaller{dump: `# configuration file /site-conf/blog.conf:
server {
    listen 80;
    server_name example.com;
}
`}
	okModule, _ := newOpsToolModule(t, okCaller, t.TempDir())
	out, err := callTool(t, okModule, "site.nginx_test", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	ok := out.(siteNginxTestResult)
	if !ok.OK || ok.Blocks != 1 {
		t.Fatalf("nginx test = %+v", ok)
	}

	badCaller := &opsToolCaller{readErr: &sitemodel.Error{
		CodeName: "nginx_test_failed", Msg: "nginx: unexpected end of file",
	}}
	badModule, _ := newOpsToolModule(t, badCaller, t.TempDir())
	out, err = callTool(t, badModule, "site.nginx_test", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	bad := out.(siteNginxTestResult)
	if bad.OK || bad.Code != "nginx_test_failed" || !strings.Contains(bad.Msg, "unexpected") {
		t.Fatalf("failed nginx test = %+v", bad)
	}
	raw, _ := json.Marshal(bad)
	if strings.Contains(string(raw), "server_name") || strings.Contains(string(raw), "dump") {
		t.Fatalf("nginx test leaked config content: %s", raw)
	}
	if _, err := toolByName(t, badModule, "site.nginx_test").Call(
		context.Background(), json.RawMessage(`{"nope":true}`)); codeOf(err) != "args_invalid" {
		t.Fatalf("unknown arg code = %q", codeOf(err))
	}
}

func TestSiteLogsTopToolIsBoundedAndSiteScoped(t *testing.T) {
	dir := t.TempDir()
	log := strings.Join([]string{
		`203.0.113.1 - - [01/Dec/2026:10:00:00 +0800] "GET /a?x=1 HTTP/1.1" 200 10 "-" "ua"`,
		`203.0.113.1 - - [01/Dec/2026:10:00:01 +0800] "GET /a HTTP/1.1" 200 10 "-" "ua"`,
		`203.0.113.2 - - [01/Dec/2026:10:00:02 +0800] "GET /b HTTP/1.1" 404 10 "-" "ua"`,
		`not a combined access line`,
	}, "\n")
	if err := os.WriteFile(filepath.Join(dir, "blog.access.log"), []byte(log), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New(Deps{LogDir: dir, Logger: testLogger()})
	out, err := callTool(t, m, "site.logs_top", map[string]any{"id": "blog", "top": 2})
	if err != nil {
		t.Fatal(err)
	}
	res := out.(siteLogsTopResult)
	if res.Lines != 3 || res.Window != int64(len(log)) {
		t.Fatalf("window/lines = %d/%d", res.Window, res.Lines)
	}
	if len(res.TopURLs) != 2 || res.TopURLs[0].Value != "/a" || res.TopURLs[0].Count != 2 {
		t.Fatalf("top urls = %+v", res.TopURLs)
	}
	if len(res.TopIPs) != 2 || res.TopIPs[0].Value != "203.0.113.1" || len(res.Status) != 2 {
		t.Fatalf("top ips/status = %+v / %+v", res.TopIPs, res.Status)
	}

	out, err = callTool(t, m, "site.logs_top", map[string]any{"id": "blog"})
	if err != nil || len(out.(siteLogsTopResult).TopURLs) != 2 {
		t.Fatalf("default top: %+v %v", out, err)
	}
	if _, err := callTool(t, m, "site.logs_top", map[string]any{"id": "blog", "top": 101}); codeOf(err) != "args_invalid" {
		t.Fatalf("top>100 code = %q", codeOf(err))
	}
	if _, err := callTool(t, m, "site.logs_top", map[string]any{"id": "../etc"}); codeOf(err) != "args_invalid" {
		t.Fatalf("traversal code = %q", codeOf(err))
	}
	if _, err := callTool(t, m, "site.logs_top", map[string]any{"id": "missing"}); codeOf(err) != "log_not_found" {
		t.Fatalf("missing log code = %q", codeOf(err))
	}
	if _, err := callTool(t, m, "site.logs_top", map[string]any{"id": "blog", "nope": 1}); codeOf(err) != "args_invalid" {
		t.Fatalf("unknown arg code = %q", codeOf(err))
	}
}

func TestSiteLogsTopRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.log")
	if err := os.WriteFile(outside, []byte("203.0.113.1 - - [x] \"GET / HTTP/1.1\" 200 1 \"-\" \"ua\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "blog.access.log")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	m := New(Deps{LogDir: dir, Logger: testLogger()})
	if _, err := callTool(t, m, "site.logs_top", map[string]any{"id": "blog"}); codeOf(err) != "log_unsafe" {
		t.Fatalf("symlink code = %q", codeOf(err))
	}
}

func TestSiteReloadToolConfirmsScopeAndPreservesFailures(t *testing.T) {
	caller := &opsToolCaller{}
	m, st := newOpsToolModule(t, caller, t.TempDir())
	seedOpsSite(t, st)

	out, err := callTool(t, m, "site.reload", map[string]any{"confirm": "nginx"})
	if err != nil {
		t.Fatal(err)
	}
	if res := out.(siteReloadResult); !res.OK || res.Scope != "nginx" || res.SiteID != "" {
		t.Fatalf("nginx reload = %+v", res)
	}
	out, err = callTool(t, m, "site.reload", map[string]any{"confirm": "blog"})
	if err != nil {
		t.Fatal(err)
	}
	if res := out.(siteReloadResult); !res.OK || res.Scope != "site" || res.SiteID != "blog" {
		t.Fatalf("site reload = %+v", res)
	}
	if len(caller.calls) != 2 || caller.calls[0] != "site.reload" {
		t.Fatalf("calls = %v", caller.calls)
	}

	if _, err := callTool(t, m, "site.reload", map[string]any{"confirm": ""}); codeOf(err) != CodeConfirmRequired {
		t.Fatalf("empty confirm code = %q", codeOf(err))
	}
	before := len(caller.calls)
	if _, err := callTool(t, m, "site.reload", map[string]any{"confirm": "missing"}); codeOf(err) != CodeSiteNotFound {
		t.Fatalf("missing site code = %q", codeOf(err))
	}
	if len(caller.calls) != before {
		t.Fatal("reload reached the agent for an unknown site")
	}
	if _, err := callTool(t, m, "site.reload", map[string]any{"confirm": "Nginx"}); codeOf(err) != "args_invalid" {
		t.Fatalf("bad confirm code = %q", codeOf(err))
	}

	bad := &opsToolCaller{reload: json.RawMessage(
		`{"ok":false,"code":"nginx_test_failed","msg":"config rejected","output":"nginx: line 1"}`)}
	badModule, _ := newOpsToolModule(t, bad, t.TempDir())
	_, err = callTool(t, badModule, "site.reload", map[string]any{"confirm": "nginx"})
	if codeOf(err) != "nginx_test_failed" || !strings.Contains(err.Error(), "nginx: line 1") {
		t.Fatalf("in-band failure = %q (%v)", codeOf(err), err)
	}
	down := &opsToolCaller{reloadErr: &sitemodel.Error{
		CodeName: "nginx_reload_failed", Msg: "reload refused",
	}}
	downModule, _ := newOpsToolModule(t, down, t.TempDir())
	if _, err := callTool(t, downModule, "site.reload", map[string]any{"confirm": "nginx"}); codeOf(err) != "nginx_reload_failed" {
		t.Fatalf("transport failure code = %q", codeOf(err))
	}
}

func TestSiteOpsToolsFollowInvokePolicy(t *testing.T) {
	m, _ := newOpsToolModule(t, &opsToolCaller{}, t.TempDir())
	for name, risk := range map[string]tool.Risk{
		"site.conflicts":  tool.RiskRead,
		"site.nginx_test": tool.RiskRead,
		"site.logs_top":   tool.RiskRead,
		"site.reload":     tool.RiskWrite,
	} {
		one := toolByName(t, m, name)
		if got := one.Risk; got != risk {
			t.Fatalf("%s risk = %s, want %s", name, got, risk)
		}
		if !strings.Contains(string(one.Schema), `"additionalProperties":false`) {
			t.Fatalf("%s schema is not strict: %s", name, one.Schema)
		}
	}
	cases := []struct {
		role string
		risk tool.Risk
		want bool
	}{
		{"", tool.RiskWrite, true},
		{auth.RoleAdmin, tool.RiskWrite, true},
		{auth.RoleOperator, tool.RiskWrite, true},
		{auth.RoleViewer, tool.RiskWrite, false},
		{auth.RoleViewer, tool.RiskRead, true},
	}
	for _, tc := range cases {
		if got := auth.CanTool(tc.role, "site", tc.risk); got != tc.want {
			t.Fatalf("CanTool(%q, site, %s) = %v, want %v", tc.role, tc.risk, got, tc.want)
		}
	}
}
