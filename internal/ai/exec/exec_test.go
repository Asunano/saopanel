package exec

// P9-6: every executable skill tool maps to one existing agent route, with the
// approval tool and risk class that route checks. This table is the contract the
// agent's manifest must keep matching; a drift here is a 403 at runtime.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/ai/agentlink"
	"saopanel/pkg/tool"
)

type call struct {
	node     string
	method   string
	path     string
	query    string
	header   http.Header
	body     []byte
	approval *agentlink.Approval
}

type fakeLink struct {
	calls []call
	// reply is called for every request; nil answers {"ok":true,"data":{}}.
	reply func(c call) agentlink.Response
}

func (f *fakeLink) Do(_ context.Context, node string, req agentlink.Request) (agentlink.Response, error) {
	body, _ := io.ReadAll(bodyReader(req))
	f.calls = append(f.calls, call{node: node, method: req.Method, path: req.Path,
		query: req.Query, header: req.Header.Clone(), body: body, approval: req.Approval})
	if f.reply != nil {
		return f.reply(f.calls[len(f.calls)-1]), nil
	}
	return agentlink.Response{Status: http.StatusOK, Body: []byte(`{"ok":true,"data":{}}`)}, nil
}

func bodyReader(req agentlink.Request) io.Reader {
	if len(req.BodyBytes) > 0 {
		return strings.NewReader(string(req.BodyBytes))
	}
	if req.Body != nil {
		return req.Body
	}
	return strings.NewReader("")
}

func (f *fakeLink) last() call { return f.calls[len(f.calls)-1] }

// toolset indexes a runner's tools by name for the table tests.
type toolset map[string]tool.Tool

func newToolset(t *testing.T, l agentlink.Link) toolset {
	t.Helper()
	out := toolset{}
	for _, tl := range New(Options{Link: l}).Tools() {
		out[tl.Name] = tl
	}
	return out
}

func (ts toolset) invoke(t *testing.T, name, args string) (any, error) {
	t.Helper()
	tl, ok := ts[name]
	if !ok {
		t.Fatalf("tool %s is not registered", name)
	}
	return tl.Call(context.Background(), json.RawMessage(args))
}

func TestExecutableToolsCoverTheP96List(t *testing.T) {
	want := []string{
		"site.list", "site.get",
		"site.preview", "site.create", "site.apply", "site.cert.issue",
		"appstore.catalog", "appstore.install",
		"docker.container.create", "docker.image.pull", "docker.container.update",
		"files.read", "files.list", "files.upload", "files.extract", "files.archive",
		"database.list", "database.backup", "database.export", "database.import",
		"site.trash.list", "site.delete", "site.restore", "site.purge",
		"site.backups", "site.backup.get", "site.backup.create", "site.backup.restore",
		"site.backup.delete", "site.backup.clone", "site.versions", "site.version.get",
		"site.version.restore", "site.cert.get", "site.cert.delete", "site.settings",
		"site.databases", "site.database.bind", "site.database.unbind",
		"database.servers", "database.server.get", "database.databases", "database.create",
		"database.drop", "database.users", "database.users.create", "database.users.drop",
		"database.grants", "database.grant", "database.grant.revoke", "database.password.set",
		"database.backups", "database.backup.get", "database.backup.restore", "database.backup.delete",
		"appstore.installed", "appstore.get", "appstore.uninstall", "appstore.start",
		"appstore.stop", "appstore.restart", "appstore.upgrade", "appstore.refresh",
	}
	got := Names(New(Options{}).Tools())
	for _, name := range want {
		found := false
		for _, g := range got {
			if g == name {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s is missing from %v", name, got)
		}
	}
	// Every write tool must need approval; a read tool must not.
	r := New(Options{})
	for _, tl := range r.Tools() {
		switch tl.Name {
		case "site.list", "site.get", "site.preview", "appstore.catalog", "files.read", "files.list",
			"files.trash.list", "files.search", "files.stat", "files.properties", "database.list",
			"logs.sources", "logs.tail", "logs.query", "logs.summary", "logs.errors", "logs.audit",
			"logs.lifecycle.get", "logs.panel_backups.list",
			"system.inventory", "system.services", "system.service.get", "system.processes",
			"cron.list", "cron.get", "cron.runs",
			"net.ping", "net.tcp_check", "net.http_probe", "net.dns", "site.probe",
			"cmd.diag", "redis.status", "redis.keys", "redis.key",
			"sec.firewall.export", "sec.firewall.takeover.preview",
			"site.trash.list", "site.backups", "site.backup.get", "site.versions",
			"site.version.get", "site.cert.get", "site.databases",
			"database.servers", "database.server.get", "database.databases",
			"database.users", "database.grants", "database.backups", "database.backup.get",
			"appstore.installed", "appstore.get":
			if tl.Risk.NeedsApproval() {
				t.Fatalf("%s is a read tool but needs approval", tl.Name)
			}
		default:
			if !tl.Risk.NeedsApproval() {
				t.Fatalf("%s is a write tool but skips approval", tl.Name)
			}
		}
	}
}

func TestToolArgsRejectUnknownFieldsAndIds(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	if _, err := ts.invoke(t, "appstore.install", `{"id":"a","extra":1}`); err == nil {
		t.Fatal("unknown field accepted")
	}
	if _, err := ts.invoke(t, "appstore.install", `{"id":"../x"}`); err == nil {
		t.Fatal("path-escaping id accepted")
	}
	if len(l.calls) != 0 {
		t.Fatalf("rejected args still reached the node: %+v", l.calls)
	}
}
