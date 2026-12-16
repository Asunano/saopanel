package exec

// P2 WS-D5: cmd.diag / cmd.run contract tests. They pin the wire shape the
// agent's /v1/cmd handlers expect, the exec-side arg validation (before any
// node call), the approval class, the NoGrant flag and the publish rule:
// cmd.run exists only when ai.exec.allow is non-empty.

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"saopanel/internal/ai/agentlink"
	"saopanel/pkg/tool"
)

func cmdToolset(t *testing.T, l *fakeLink, allow ...string) toolset {
	t.Helper()
	out := toolset{}
	for _, tl := range New(Options{Link: l, Allow: allow}).cmdTools() {
		out[tl.Name] = tl
	}
	return out
}

func cmdRunJSON(t *testing.T, command string, args []string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"command": command, "args": args})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestCmdToolsPublishing(t *testing.T) {
	off := New(Options{})
	if got := Names(off.cmdTools()); !reflect.DeepEqual(got, []string{"cmd.diag"}) {
		t.Fatalf("allow empty cmdTools = %v, want [cmd.diag]", got)
	}
	if strings.Contains(strings.Join(Names(off.Tools()), ","), "cmd.run") {
		t.Fatal("cmd.run is published with an empty allow list")
	}
	if !strings.Contains(strings.Join(Names(off.Tools()), ","), "cmd.diag") {
		t.Fatal("cmd.diag is missing from Tools()")
	}

	allow := []string{"/usr/bin/stat", "/bin/echo"}
	on := New(Options{Allow: allow})
	tools := on.cmdTools()
	if got := Names(tools); !reflect.DeepEqual(got, []string{"cmd.diag", "cmd.run"}) {
		t.Fatalf("allow non-empty cmdTools = %v, want [cmd.diag cmd.run]", got)
	}
	diag, run := tools[0], tools[1]
	if diag.Risk != tool.RiskRead || !diag.Idempotent || diag.Timeout != 15*time.Second ||
		!json.Valid(diag.Schema) {
		t.Fatalf("cmd.diag descriptor = risk=%v idem=%v timeout=%v schemaValid=%v",
			diag.Risk, diag.Idempotent, diag.Timeout, json.Valid(diag.Schema))
	}
	if run.Risk != tool.RiskWrite || run.Idempotent || !run.NoGrant ||
		run.Timeout != 20*time.Second || !json.Valid(run.Schema) {
		t.Fatalf("cmd.run descriptor = risk=%v idem=%v noGrant=%v timeout=%v schemaValid=%v",
			run.Risk, run.Idempotent, run.NoGrant, run.Timeout, json.Valid(run.Schema))
	}
	for _, p := range allow {
		if !strings.Contains(run.Desc, p) || !strings.Contains(string(run.Schema), p) {
			t.Fatalf("cmd.run desc/schema do not name %q: desc=%q schema=%s", p, run.Desc, run.Schema)
		}
	}
}

func TestCmdDiagMapsToRoute(t *testing.T) {
	l := &fakeLink{}
	ts := cmdToolset(t, l)
	cases := []struct {
		args string
		want map[string]any
	}{
		{`{"command":"uptime"}`, map[string]any{"command": "uptime"}},
		{`{"command":"uname"}`, map[string]any{"command": "uname"}},
		{`{"command":"free"}`, map[string]any{"command": "free"}},
		{`{"command":"ip_addr"}`, map[string]any{"command": "ip_addr"}},
		{`{"command":"ip_route"}`, map[string]any{"command": "ip_route"}},
		{`{"command":"df"}`, map[string]any{"command": "df"}},
		{`{"command":"df","mount":"/var/lib"}`, map[string]any{"command": "df", "mount": "/var/lib"}},
		{`{"command":"ps_top"}`, map[string]any{"command": "ps_top", "top": float64(15)}},
		{`{"command":"ps_top","top":5}`, map[string]any{"command": "ps_top", "top": float64(5)}},
		{`{"command":"systemctl_status","unit":"ssh.service"}`,
			map[string]any{"command": "systemctl_status", "unit": "ssh.service"}},
		{`{"command":"journalctl_unit","unit":"ssh.service"}`,
			map[string]any{"command": "journalctl_unit", "unit": "ssh.service", "lines": float64(100)}},
		{`{"command":"journalctl_unit","unit":"ssh.service","lines":50}`,
			map[string]any{"command": "journalctl_unit", "unit": "ssh.service", "lines": float64(50)}},
	}
	for _, tc := range cases {
		if _, err := ts.invoke(t, "cmd.diag", tc.args); err != nil {
			t.Fatalf("cmd.diag %s: %v", tc.args, err)
		}
		c := l.last()
		if c.method != "POST" || c.path != "/v1/cmd/diag" || c.query != "" {
			t.Fatalf("cmd.diag %s call = %s %s?%s", tc.args, c.method, c.path, c.query)
		}
		if c.header.Get("Content-Type") != "application/json" {
			t.Fatalf("cmd.diag %s Content-Type = %q", tc.args, c.header.Get("Content-Type"))
		}
		requireNoApproval(t, c)
		if got := decodeBody(t, c); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("cmd.diag %s body = %v, want %v", tc.args, got, tc.want)
		}
	}
}

func TestCmdDiagReturnsAgentData(t *testing.T) {
	l := &fakeLink{reply: func(call) agentlink.Response {
		return agentlink.Response{Status: 200,
			Body: []byte(`{"ok":true,"data":{"command":"uptime","ok":true,"stdout":"up"}}`)}
	}}
	ts := cmdToolset(t, l)
	v, err := ts.invoke(t, "cmd.diag", `{"command":"uptime"}`)
	if err != nil {
		t.Fatal(err)
	}
	raw, ok := v.(json.RawMessage)
	if !ok || !strings.Contains(string(raw), `"stdout":"up"`) {
		t.Fatalf("cmd.diag result = %T %v", v, v)
	}
}

var invalidCmdDiagArgs = []string{
	`{}`,
	`{"command":""}`,
	`{"command":"rm"}`,
	`{"command":"uptime","unit":"ssh.service"}`,
	`{"command":"uname","lines":10}`,
	`{"command":"free","top":3}`,
	`{"command":"ip_addr","mount":"/"}`,
	`{"command":"df","unit":"ssh.service"}`,
	`{"command":"df","lines":10}`,
	`{"command":"df","top":5}`,
	`{"command":"df","mount":"relative/path"}`,
	`{"command":"df","mount":"/tmp/../etc"}`,
	`{"command":"df","mount":"/tmp/with space"}`,
	`{"command":"df","mount":"/tmp/\u0000x"}`,
	`{"command":"ps_top","unit":"ssh.service"}`,
	`{"command":"ps_top","mount":"/"}`,
	`{"command":"ps_top","lines":10}`,
	`{"command":"ps_top","top":0}`,
	`{"command":"ps_top","top":51}`,
	`{"command":"systemctl_status"}`,
	`{"command":"systemctl_status","unit":"bad unit"}`,
	`{"command":"systemctl_status","unit":"--now"}`,
	`{"command":"systemctl_status","unit":"a;rm"}`,
	`{"command":"systemctl_status","unit":"ssh.service","lines":10}`,
	`{"command":"systemctl_status","unit":"ssh.service","mount":"/"}`,
	`{"command":"systemctl_status","unit":"ssh.service","top":5}`,
	`{"command":"journalctl_unit"}`,
	`{"command":"journalctl_unit","unit":"ssh.service","lines":0}`,
	`{"command":"journalctl_unit","unit":"ssh.service","lines":501}`,
	`{"command":"journalctl_unit","unit":"../bad"}`,
	`{"command":"journalctl_unit","unit":"ssh.service","mount":"/"}`,
	`{"command":"journalctl_unit","unit":"ssh.service","top":5}`,
	`{"command":"uptime","flag":"-a"}`,
	`{"command":"uptime","extra":1}`,
}

func TestCmdDiagRejectsInvalidArgs(t *testing.T) {
	l := &fakeLink{}
	ts := cmdToolset(t, l)
	cases := append([]string{}, invalidCmdDiagArgs...)
	cases = append(cases,
		`{"command":"systemctl_status","unit":"`+strings.Repeat("a", 129)+`"}`,
		`{"command":"journalctl_unit","unit":"`+strings.Repeat("a", 129)+`"}`,
	)
	for _, args := range cases {
		_, err := ts.invoke(t, "cmd.diag", args)
		if err == nil || !strings.Contains(err.Error(), "args_invalid") {
			t.Fatalf("cmd.diag %s = %v, want args_invalid", args, err)
		}
	}
	if len(l.calls) != 0 {
		t.Fatalf("invalid cmd.diag reached the node: %+v", l.calls)
	}
}

func TestCmdRunRejectsInvalidArgs(t *testing.T) {
	l := &fakeLink{}
	ts := cmdToolset(t, l, "/usr/bin/stat")
	tooMany := make([]string, 33)
	for i := range tooMany {
		tooMany[i] = "x"
	}
	cases := []struct{ args, want string }{
		{`{"command":"/bin/ls"}`, "not in ai.exec.allow"},
		{`{"command":"usr/bin/stat"}`, "not in ai.exec.allow"},
		{`{"command":"/usr/bin/../usr/bin/stat"}`, "not in ai.exec.allow"},
		{`{"command":""}`, "command is required"},
		{`{"command":"/usr/bin/stat","shell":true}`, "unknown field"},
		{cmdRunJSON(t, "/usr/bin/stat", tooMany), "more than 32"},
		{cmdRunJSON(t, "/usr/bin/stat", []string{strings.Repeat("a", 1025)}), "longer than 1024"},
		{cmdRunJSON(t, "/usr/bin/stat", []string{"a\x00b"}), "NUL"},
	}
	for _, tc := range cases {
		_, err := ts.invoke(t, "cmd.run", tc.args)
		if err == nil || !strings.Contains(err.Error(), "args_invalid") ||
			!strings.Contains(err.Error(), tc.want) {
			t.Fatalf("cmd.run %s = %v, want args_invalid containing %q", tc.args, err, tc.want)
		}
	}
	if len(l.calls) != 0 {
		t.Fatalf("invalid cmd.run reached the node: %+v", l.calls)
	}
	empty := &fakeLink{}
	if _, err := New(Options{Link: empty}).cmdRunTool().Call(context.Background(),
		json.RawMessage(`{"command":"/usr/bin/stat"}`)); err == nil ||
		!strings.Contains(err.Error(), "not in ai.exec.allow") || len(empty.calls) != 0 {
		t.Fatalf("empty allow cmd.run = %v calls=%d", err, len(empty.calls))
	}
}

func TestCmdRunMapsToRoute(t *testing.T) {
	l := &fakeLink{}
	ts := cmdToolset(t, l, "/usr/bin/stat", "/bin/echo")
	if _, err := ts.invoke(t, "cmd.run", `{"command":"/usr/bin/stat","args":["-c","%s","/etc/hosts"]}`); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != "POST" || c.path != "/v1/cmd/run" || c.query != "" {
		t.Fatalf("cmd.run call = %s %s?%s", c.method, c.path, c.query)
	}
	if c.header.Get("Content-Type") != "application/json" {
		t.Fatalf("cmd.run Content-Type = %q", c.header.Get("Content-Type"))
	}
	requireApproval(t, c, "cmd.run", "write")
	want := map[string]any{"command": "/usr/bin/stat", "args": []any{"-c", "%s", "/etc/hosts"}}
	if got := decodeBody(t, c); !reflect.DeepEqual(got, want) {
		t.Fatalf("cmd.run body = %v, want %v", got, want)
	}
	if _, err := ts.invoke(t, "cmd.run", `{"command":"/bin/echo"}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	requireApproval(t, c, "cmd.run", "write")
	body := decodeBody(t, c)
	args, ok := body["args"].([]any)
	if !ok || len(args) != 0 || body["command"] != "/bin/echo" || len(body) != 2 {
		t.Fatalf("cmd.run omitted-args body = %v", body)
	}
}
