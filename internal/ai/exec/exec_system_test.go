package exec

// System skill tools: inventory, services, processes and the destructive kill,
// including args validation that keeps bad units/PIDs off the node.

import (
	"net/http"
	"strings"
	"testing"
)

func TestSystemReadToolsMapToRoutes(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	cases := []struct {
		tool, args, path string
		query            map[string]string
	}{
		{"system.inventory", `{}`, "/v1/inventory", nil},
		{"system.services", `{"query":"ssh","state":"active","limit":10}`, "/v1/services",
			map[string]string{"query": "ssh", "state": "active", "limit": "10"}},
		{"system.services", `{}`, "/v1/services", nil},
		{"system.service.get", `{"unit":"nginx.service"}`, "/v1/services/nginx.service", nil},
		{"system.processes", `{"query":"nginx","sort":"cpu","limit":5}`, "/v1/processes",
			map[string]string{"query": "nginx", "sort": "cpu", "limit": "5"}},
	}
	for _, tc := range cases {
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

func TestSystemWriteToolsMapToRoutes(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	if _, err := ts.invoke(t, "system.service", `{"unit":"nginx.service","action":"restart"}`); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodPost || c.path != "/v1/services/nginx.service/restart" {
		t.Fatalf("service call = %s %s", c.method, c.path)
	}
	requireApproval(t, c, "system.service", "write")
	if string(c.body) != "{}" {
		t.Fatalf("service body = %s, want {}", c.body)
	}
	if _, err := ts.invoke(t, "system.service",
		`{"unit":"saopanel.service","action":"stop","confirm":"saopanel.service"}`); err != nil {
		t.Fatal(err)
	}
	if body := decodeBody(t, l.last()); body["confirm"] != "saopanel.service" {
		t.Fatalf("confirm body = %v", body)
	}
	if _, err := ts.invoke(t, "system.process.kill", `{"pid":1234}`); err != nil {
		t.Fatal(err)
	}
	kill := l.last()
	if kill.method != http.MethodDelete || kill.path != "/v1/processes/1234" ||
		kill.query != "confirm=1234" {
		t.Fatalf("kill call = %s %s?%s", kill.method, kill.path, kill.query)
	}
	requireApproval(t, kill, "system.process.kill", "destructive")
	if len(kill.body) != 0 {
		t.Fatalf("kill sent body %s", kill.body)
	}
}

func TestSystemArgsRejectBadUnitActionPID(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	bad := []struct{ tool, args string }{
		{"system.service", `{"unit":"nginx.service","action":"reload"}`},
		{"system.service", `{"unit":"../nginx.service","action":"start"}`},
		{"system.service", `{"unit":"a/b.service","action":"start"}`},
		{"system.service", `{"unit":"nginx.service","action":"start","extra":1}`},
		{"system.service.get", `{"unit":"a b"}`},
		{"system.service.get", `{"unit":"` + strings.Repeat("a", 129) + `"}`},
		{"system.services", `{"state":"bogus"}`},
		{"system.services", `{"limit":0}`},
		{"system.services", `{"limit":501}`},
		{"system.services", `{"query":"` + strings.Repeat("a", 129) + `"}`},
		{"system.processes", `{"sort":"name"}`},
		{"system.processes", `{"limit":501}`},
		{"system.process.kill", `{"pid":0}`},
		{"system.process.kill", `{"pid":-5}`},
		{"system.process.kill", `{"pid":"12"}`},
		{"system.process.kill", `{"pid":12,"extra":true}`},
	}
	for _, tc := range bad {
		if _, err := ts.invoke(t, tc.tool, tc.args); err == nil ||
			!strings.Contains(err.Error(), "args_invalid") {
			t.Fatalf("%s %s = %v, want args_invalid", tc.tool, tc.args, err)
		}
	}
	if len(l.calls) != 0 {
		t.Fatalf("rejected system args reached the node: %+v", l.calls)
	}
}
