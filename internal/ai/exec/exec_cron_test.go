package exec

// Cron skill tools: routes, approval tools, If-Match preconditions and the
// strict task schema validation.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestCronReadToolsMapToRoutes(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	if _, err := ts.invoke(t, "cron.list", `{}`); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodGet || c.path != "/v1/cron/tasks" {
		t.Fatalf("list call = %s %s", c.method, c.path)
	}
	requireNoApproval(t, c)
	if _, err := ts.invoke(t, "cron.get", `{"id":"nightly"}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	if c.method != http.MethodGet || c.path != "/v1/cron/tasks/nightly" {
		t.Fatalf("get call = %s %s", c.method, c.path)
	}
	requireNoApproval(t, c)
	if _, err := ts.invoke(t, "cron.runs", `{"task":"nightly","limit":20}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	if c.method != http.MethodGet || c.path != "/v1/cron/runs" {
		t.Fatalf("runs call = %s %s", c.method, c.path)
	}
	requireQuery(t, c, map[string]string{"task": "nightly", "limit": "20"})
	requireNoApproval(t, c)
	if _, err := ts.invoke(t, "cron.runs", `{"task_id":"nightly"}`); err != nil {
		t.Fatal(err)
	}
	requireQuery(t, l.last(), map[string]string{"task": "nightly"})
}

func TestCronCreateAndUpdateMapToRoutes(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	create := `{"id":"nightly","name":"Nightly","expr":"0 3 * * *","command":"/bin/true",` +
		`"type":"shell","enabled":true,"timeout_sec":60}`
	if _, err := ts.invoke(t, "cron.create", create); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodPost || c.path != "/v1/cron/tasks" {
		t.Fatalf("create call = %s %s", c.method, c.path)
	}
	requireApproval(t, c, "cron.write", "write")
	body := decodeBody(t, c)
	if body["id"] != "nightly" || body["name"] != "Nightly" || body["expr"] != "0 3 * * *" ||
		body["command"] != "/bin/true" || body["type"] != "shell" || body["enabled"] != true {
		t.Fatalf("create body = %v", body)
	}
	update := `{"id":"nightly","name":"Nightly 2","expr":"0 4 * * *","command":"/bin/true",` +
		`"type":"shell","expected_version":2}`
	if _, err := ts.invoke(t, "cron.update", update); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	if c.method != http.MethodPut || c.path != "/v1/cron/tasks/nightly" {
		t.Fatalf("update call = %s %s", c.method, c.path)
	}
	requireApproval(t, c, "cron.write", "write")
	body = decodeBody(t, c)
	if body["id"] != "nightly" || body["expected_version"] != float64(2) ||
		body["name"] != "Nightly 2" {
		t.Fatalf("update body = %v", body)
	}
}

func TestCronTypedPayloadPassesThrough(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	raw := `{"name":"backup","expr":"0 2 * * *","type":"backup","params":{` +
		`"source":"/opt/app","dest":"/opt/backup","keep":3,"prefix":"app"},` +
		`"run_as":"root","confirm":"backup","backend":"internal","overlap":"skip","catch_up":true}`
	if _, err := ts.invoke(t, "cron.create", raw); err != nil {
		t.Fatal(err)
	}
	body := decodeBody(t, l.last())
	params, ok := body["params"].(map[string]any)
	if !ok || params["source"] != "/opt/app" || params["dest"] != "/opt/backup" ||
		params["keep"] != float64(3) || params["prefix"] != "app" {
		t.Fatalf("typed params = %v", body["params"])
	}
	if body["run_as"] != "root" || body["confirm"] != "backup" {
		t.Fatalf("root confirm body = %v", body)
	}
}

func TestCronConditionalWritesSendIfMatch(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	if _, err := ts.invoke(t, "cron.delete", `{"id":"nightly","expected_version":3}`); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodDelete || c.path != "/v1/cron/tasks/nightly" {
		t.Fatalf("delete call = %s %s", c.method, c.path)
	}
	requireApproval(t, c, "cron.write", "write")
	if got := c.header.Get("If-Match"); got != `"cron:nightly:3"` {
		t.Fatalf("delete If-Match = %q", got)
	}
	for _, tc := range []struct{ tool, path string }{
		{"cron.enable", "/v1/cron/tasks/nightly/enable"},
		{"cron.disable", "/v1/cron/tasks/nightly/disable"},
	} {
		if _, err := ts.invoke(t, tc.tool, `{"id":"nightly","expected_version":4}`); err != nil {
			t.Fatal(err)
		}
		call := l.last()
		if call.method != http.MethodPost || call.path != tc.path {
			t.Fatalf("%s call = %s %s", tc.tool, call.method, call.path)
		}
		requireApproval(t, call, "cron.write", "write")
		if got := call.header.Get("If-Match"); got != `"cron:nightly:4"` {
			t.Fatalf("%s If-Match = %q", tc.tool, got)
		}
	}
	// Without expected_version no header is invented; the agent answers 428.
	if _, err := ts.invoke(t, "cron.delete", `{"id":"nightly"}`); err != nil {
		t.Fatal(err)
	}
	if got := l.last().header.Get("If-Match"); got != "" {
		t.Fatalf("unexpected If-Match %q", got)
	}
}

func TestCronRunMapsToRouteWithConfirm(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	if _, err := ts.invoke(t, "cron.run", `{"id":"nightly","confirm":"nightly"}`); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodPost || c.path != "/v1/cron/tasks/nightly/run" {
		t.Fatalf("run call = %s %s", c.method, c.path)
	}
	requireQuery(t, c, map[string]string{"confirm": "nightly"})
	requireApproval(t, c, "cron.run", "write")
	if string(c.body) != "{}" {
		t.Fatalf("run body = %s, want {}", c.body)
	}
}

func TestCronArgsRejectInvalidIDsAndDefinitions(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	bad := []struct{ tool, args string }{
		{"cron.get", `{"id":"../x"}`},
		{"cron.get", `{"id":"a/b"}`},
		{"cron.get", `{"id":"."}`},
		{"cron.get", `{"id":""}`},
		{"cron.get", `{"id":"` + strings.Repeat("a", 65) + `"}`},
		{"cron.create", `{"expr":"","type":"shell","command":"/bin/true"}`},
		{"cron.create", `{"expr":"* * * * *","type":"shell"}`},
		{"cron.create", `{"expr":"* * * * *","type":"cron","command":"x"}`},
		{"cron.create", `{"expr":"* * * * *","type":"backup"}`},
		{"cron.create", `{"expr":"* * * * *","type":"backup","params":{"source":"/a"}}`},
		{"cron.create", `{"expr":"* * * * *","type":"url","params":{}}`},
		{"cron.create", `{"expr":"* * * * *","type":"log","params":{"path":"/var/log"}}`},
		{"cron.create", `{"expr":"* * * * *","type":"database_backup","params":{}}`},
		{"cron.create", `{"expr":"* * * * *","type":"shell","command":"x","extra":1}`},
		{"cron.create", `{"expr":"* * * * *","type":"shell","command":"x","params":{"bogus":1}}`},
		{"cron.create", `{"expr":"* * * * *","type":"shell","command":"x","run_as":"root"}`},
		{"cron.create", `{"expr":"* * * * *","type":"shell","command":"x","id":"a b"}`},
		{"cron.update", `{"id":"nightly","expr":"* * * * *","type":"shell","command":"x","expected_version":0}`},
		{"cron.delete", `{"id":"nightly","expected_version":0}`},
		{"cron.enable", `{"id":"nightly","expected_version":-1}`},
		{"cron.runs", `{"limit":0}`},
		{"cron.runs", `{"limit":201}`},
		{"cron.runs", `{"task":"a","task_id":"b"}`},
		{"cron.run", `{"id":"nightly","extra":1}`},
	}
	for _, tc := range bad {
		if _, err := ts.invoke(t, tc.tool, tc.args); err == nil ||
			!strings.Contains(err.Error(), "args_invalid") {
			t.Fatalf("%s %s = %v, want args_invalid", tc.tool, tc.args, err)
		}
	}
	if len(l.calls) != 0 {
		t.Fatalf("rejected cron args reached the node: %+v", l.calls)
	}
	// A raw JSON check guards the schema byte budget from an accidental typo.
	if !json.Valid([]byte(cronCreateSchema)) || !json.Valid([]byte(cronUpdateSchema)) {
		t.Fatal("cron schema is not valid JSON")
	}
}
