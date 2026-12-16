package exec

// P1 WS-D4: advanced firewall tools. Each test pins the wire shape the agent
// /v1/firewall/* handlers require: method, path/query, JSON body, header,
// approval tool/risk and the confirm phrase or enum rejected before any call.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"saopanel/pkg/tool"
)

func firewallToolset(t *testing.T, l *fakeLink) toolset {
	t.Helper()
	out := toolset{}
	for _, tl := range New(Options{Link: l}).firewallTools() {
		out[tl.Name] = tl
	}
	return out
}

func requireJSONBody(t *testing.T, c call) map[string]any {
	t.Helper()
	if got := c.header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("%s %s Content-Type = %q, want application/json", c.method, c.path, got)
	}
	if c.query != "" {
		t.Fatalf("%s %s sent unexpected query %q", c.method, c.path, c.query)
	}
	return decodeBody(t, c)
}

func assertArgError(t *testing.T, l *fakeLink, ts toolset, name, args, want string) {
	t.Helper()
	before := len(l.calls)
	_, err := ts.invoke(t, name, args)
	if err == nil || !strings.Contains(err.Error(), "args_invalid") ||
		!strings.Contains(err.Error(), want) {
		t.Fatalf("%s %s = %v, want args_invalid containing %q", name, args, err, want)
	}
	if len(l.calls) != before {
		t.Fatalf("%s %s reached the node: %+v", name, args, l.calls[before:])
	}
}

func TestFirewallToolsInventory(t *testing.T) {
	want := []struct {
		name string
		risk tool.Risk
	}{
		{"sec.firewall.export", tool.RiskRead},
		{"sec.firewall.import", tool.RiskDestructive},
		{"sec.firewall.takeover.preview", tool.RiskRead},
		{"sec.firewall.takeover", tool.RiskDestructive},
		{"sec.firewall.forward.add", tool.RiskWrite},
		{"sec.firewall.forward.delete", tool.RiskDestructive},
		{"sec.firewall.enable", tool.RiskDestructive},
		{"sec.firewall.disable", tool.RiskDestructive},
		{"sec.firewall.ping", tool.RiskWrite},
		{"sec.firewall.persist", tool.RiskWrite},
		{"sec.firewall.backend", tool.RiskWrite},
	}
	got := New(Options{}).firewallTools()
	if len(got) != len(want) {
		t.Fatalf("firewallTools() returned %d tools, want %d", len(got), len(want))
	}
	for i, tw := range want {
		if got[i].Name != tw.name || got[i].Risk != tw.risk || !json.Valid(got[i].Schema) {
			t.Fatalf("tool[%d] = %s/%v schema valid=%v, want %s/%v",
				i, got[i].Name, got[i].Risk, json.Valid(got[i].Schema), tw.name, tw.risk)
		}
	}
}

func TestFirewallReadToolsMapToRoutes(t *testing.T) {
	l := &fakeLink{}
	ts := firewallToolset(t, l)
	if _, err := ts.invoke(t, "sec.firewall.export", `{}`); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodGet || c.path != "/v1/firewall/export" || len(c.body) != 0 {
		t.Fatalf("export call = %s %s body=%s", c.method, c.path, c.body)
	}
	requireQuery(t, c, nil)
	requireNoApproval(t, c)
	if c.header.Get("Content-Type") != "" {
		t.Fatalf("export sent Content-Type %q", c.header.Get("Content-Type"))
	}
	if _, err := ts.invoke(t, "sec.firewall.export", `{"include_all":true}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	if c.method != http.MethodGet || c.path != "/v1/firewall/export" {
		t.Fatalf("export include_all call = %s %s", c.method, c.path)
	}
	requireQuery(t, c, map[string]string{"include_all": "true"})
	requireNoApproval(t, c)
	if _, err := ts.invoke(t, "sec.firewall.takeover.preview",
		`{"target":"ufw","include_all":true,"guard_ports":[22,443]}`); err != nil {
		t.Fatal(err)
	}
	prev := l.last()
	if prev.method != http.MethodPost || prev.path != "/v1/firewall/takeover/preview" {
		t.Fatalf("preview call = %s %s", prev.method, prev.path)
	}
	requireNoApproval(t, prev)
	body := requireJSONBody(t, prev)
	if body["target"] != "ufw" || body["include_all"] != true || body["confirm"] != nil ||
		!strings.Contains(string(prev.body), `"guard_ports":[22,443]`) {
		t.Fatalf("preview body = %v", body)
	}
}

func TestFirewallForwardToolsMapToRoutes(t *testing.T) {
	l := &fakeLink{}
	ts := firewallToolset(t, l)
	args := `{"backend":"iptables","family":"ipv4","protocol":"tcp","public_port":8080,` +
		`"destination_ip":"10.0.0.5","destination_port":80,"forward_rule":true,"note":"web"}`
	if _, err := ts.invoke(t, "sec.firewall.forward.add", args); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodPost || c.path != "/v1/firewall/forwards" {
		t.Fatalf("forward.add call = %s %s", c.method, c.path)
	}
	requireApproval(t, c, "firewall.forward.add", "write")
	body := requireJSONBody(t, c)
	if body["backend"] != "iptables" || body["family"] != "ipv4" || body["protocol"] != "tcp" ||
		body["public_port"] != float64(8080) || body["destination_ip"] != "10.0.0.5" ||
		body["destination_port"] != float64(80) || body["forward_rule"] != true || body["note"] != "web" {
		t.Fatalf("forward.add body = %v", body)
	}
	id := "0123456789abcdef"
	if _, err := ts.invoke(t, "sec.firewall.forward.delete",
		`{"id":"`+id+`","confirm":"`+id+`"}`); err != nil {
		t.Fatal(err)
	}
	d := l.last()
	if d.method != http.MethodDelete || d.path != "/v1/firewall/forwards/"+id ||
		d.query != "confirm="+url.QueryEscape(id) || len(d.body) != 0 {
		t.Fatalf("forward.delete call = %s %s?%s body=%s", d.method, d.path, d.query, d.body)
	}
	requireApproval(t, d, "firewall.forward.delete", "destructive")
	if d.header.Get("Content-Type") != "" {
		t.Fatalf("forward.delete sent Content-Type %q", d.header.Get("Content-Type"))
	}
}

func TestFirewallToggleAndPingTools(t *testing.T) {
	l := &fakeLink{}
	ts := firewallToolset(t, l)
	if _, err := ts.invoke(t, "sec.firewall.enable",
		`{"backend":"ufw","confirm":"ENABLE FIREWALL","guard_ports":[22,443]}`); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodPost || c.path != "/v1/firewall/enable" {
		t.Fatalf("enable call = %s %s", c.method, c.path)
	}
	requireApproval(t, c, "firewall.enable", "destructive")
	body := requireJSONBody(t, c)
	if body["confirm"] != "ENABLE FIREWALL" || body["backend"] != "ufw" ||
		!strings.Contains(string(c.body), `"guard_ports":[22,443]`) {
		t.Fatalf("enable body = %v", body)
	}
	if _, err := ts.invoke(t, "sec.firewall.disable",
		`{"confirm":"DISABLE FIREWALL"}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	if c.method != http.MethodPost || c.path != "/v1/firewall/disable" {
		t.Fatalf("disable call = %s %s", c.method, c.path)
	}
	requireApproval(t, c, "firewall.disable", "destructive")
	if body := requireJSONBody(t, c); body["confirm"] != "DISABLE FIREWALL" {
		t.Fatalf("disable body = %v", body)
	}
	if _, err := ts.invoke(t, "sec.firewall.ping", `{"enabled":false}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	if c.method != http.MethodPost || c.path != "/v1/firewall/ping" {
		t.Fatalf("ping call = %s %s", c.method, c.path)
	}
	requireApproval(t, c, "firewall.ping", "write")
	if body := requireJSONBody(t, c); body["enabled"] != false {
		t.Fatalf("ping body = %v", body)
	}
}

func TestFirewallPersistAndBackendTools(t *testing.T) {
	l := &fakeLink{}
	ts := firewallToolset(t, l)
	if _, err := ts.invoke(t, "sec.firewall.persist", `{"backend":"nftables"}`); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodPost || c.path != "/v1/firewall/persist" {
		t.Fatalf("persist call = %s %s", c.method, c.path)
	}
	requireApproval(t, c, "firewall.persist", "write")
	if body := requireJSONBody(t, c); body["backend"] != "nftables" {
		t.Fatalf("persist body = %v", body)
	}
	if _, err := ts.invoke(t, "sec.firewall.persist", `{}`); err != nil {
		t.Fatalf("persist with omitted backend: %v", err)
	}
	if _, err := ts.invoke(t, "sec.firewall.backend", `{"mode":"firewalld"}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	if c.method != http.MethodPost || c.path != "/v1/firewall/backend/switch" {
		t.Fatalf("backend call = %s %s", c.method, c.path)
	}
	requireApproval(t, c, "firewall.backend.switch", "write")
	if body := requireJSONBody(t, c); body["mode"] != "firewalld" {
		t.Fatalf("backend body = %v", body)
	}
}

func TestFirewallImportTool(t *testing.T) {
	l := &fakeLink{}
	ts := firewallToolset(t, l)
	args := `{"format":"saopanel-firewall/v1","backend":"iptables","confirm":"IMPORT FIREWALL RULES",` +
		`"include_unmanaged":true,"include_all":true,"adopt_unmanaged":true,"configured_mode":"iptables",` +
		`"exported_at":"2026-12-01T00:00:00Z",` +
		`"rules":[{"marker":"saopanel:0123456789abcdef","backend":"iptables","family":"ipv4",` +
		`"direction":"in","action":"allow","protocol":"tcp","ports":"80","source":"0.0.0.0/0","note":"web"}],` +
		`"forwards":[{"backend":"iptables","family":"ipv4","protocol":"tcp","public_port":"8080",` +
		`"destination_ip":"10.0.0.5","destination_port":"80"}],"settings":{"ping":true}}`
	if _, err := ts.invoke(t, "sec.firewall.import", args); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodPost || c.path != "/v1/firewall/import" {
		t.Fatalf("import call = %s %s", c.method, c.path)
	}
	requireApproval(t, c, "firewall.import", "destructive")
	body := requireJSONBody(t, c)
	if body["format"] != "saopanel-firewall/v1" || body["backend"] != "iptables" ||
		body["confirm"] != "IMPORT FIREWALL RULES" || body["include_unmanaged"] != true ||
		body["include_all"] != true || body["adopt_unmanaged"] != true ||
		body["configured_mode"] != "iptables" || body["exported_at"] != "2026-12-01T00:00:00Z" {
		t.Fatalf("import body = %v", body)
	}
	rules, _ := body["rules"].([]any)
	forwards, _ := body["forwards"].([]any)
	settings, _ := body["settings"].(map[string]any)
	if len(rules) != 1 || len(forwards) != 1 || settings["ping"] != true {
		t.Fatalf("import body = %v", body)
	}
}

func TestFirewallTakeoverTools(t *testing.T) {
	l := &fakeLink{}
	ts := firewallToolset(t, l)
	if _, err := ts.invoke(t, "sec.firewall.takeover.preview", `{}`); err != nil {
		t.Fatal(err)
	}
	prev := l.last()
	if prev.method != http.MethodPost || prev.path != "/v1/firewall/takeover/preview" {
		t.Fatalf("takeover preview call = %s %s", prev.method, prev.path)
	}
	requireNoApproval(t, prev)
	body := requireJSONBody(t, prev)
	if _, has := body["confirm"]; has || body["target"] != "" {
		t.Fatalf("takeover preview body = %v", body)
	}
	if _, err := ts.invoke(t, "sec.firewall.takeover",
		`{"target":"iptables","confirm":"TAKE OVER iptables","include_all":true,"guard_ports":[22]}`); err != nil {
		t.Fatal(err)
	}
	apply := l.last()
	if apply.method != http.MethodPost || apply.path != "/v1/firewall/takeover" {
		t.Fatalf("takeover call = %s %s", apply.method, apply.path)
	}
	requireApproval(t, apply, "firewall.takeover", "destructive")
	body = requireJSONBody(t, apply)
	if body["target"] != "iptables" || body["confirm"] != "TAKE OVER iptables" ||
		body["include_all"] != true || !strings.Contains(string(apply.body), `"guard_ports":[22]`) {
		t.Fatalf("takeover body = %v", body)
	}
}

func TestFirewallConfirmRejections(t *testing.T) {
	l := &fakeLink{}
	ts := firewallToolset(t, l)
	bad := []struct{ tool, args, want string }{
		{"sec.firewall.import", `{"format":"saopanel-firewall/v1"}`, "confirm must be IMPORT FIREWALL RULES"},
		{"sec.firewall.import", `{"format":"saopanel-firewall/v1","confirm":"import firewall rules"}`, "confirm must be IMPORT FIREWALL RULES"},
		{"sec.firewall.enable", `{"backend":"ufw"}`, "confirm must be ENABLE FIREWALL"},
		{"sec.firewall.enable", `{"confirm":"DISABLE FIREWALL"}`, "confirm must be ENABLE FIREWALL"},
		{"sec.firewall.disable", `{}`, "confirm must be DISABLE FIREWALL"},
		{"sec.firewall.disable", `{"confirm":"ENABLE FIREWALL"}`, "confirm must be DISABLE FIREWALL"},
		{"sec.firewall.takeover", `{"target":"ufw"}`, "confirm must be TAKE OVER ufw"},
		{"sec.firewall.takeover", `{"target":"ufw","confirm":"TAKE OVER iptables"}`, "confirm must be TAKE OVER ufw"},
		{"sec.firewall.takeover", `{"target":"ufw","confirm":"ufw"}`, "confirm must be TAKE OVER ufw"},
		{"sec.firewall.forward.delete", `{"id":"0123456789abcdef"}`, "confirm must be 0123456789abcdef"},
		{"sec.firewall.forward.delete", `{"id":"0123456789abcdef","confirm":"fedcba9876543210"}`, "confirm must be 0123456789abcdef"},
	}
	for _, tc := range bad {
		assertArgError(t, l, ts, tc.tool, tc.args, tc.want)
	}
}

func TestFirewallInvalidEnums(t *testing.T) {
	l := &fakeLink{}
	ts := firewallToolset(t, l)
	bad := []struct{ tool, args, want string }{
		{"sec.firewall.export", `{"include_all":true,"extra":1}`, "unknown field"},
		{"sec.firewall.import", `{"format":"wrong","confirm":"IMPORT FIREWALL RULES"}`, "format must be saopanel-firewall/v1"},
		{"sec.firewall.import", `{"format":"saopanel-firewall/v1","backend":"pf","confirm":"IMPORT FIREWALL RULES"}`, "backend must be"},
		{"sec.firewall.takeover.preview", `{"target":"pf"}`, "target must be"},
		{"sec.firewall.takeover", `{"confirm":"TAKE OVER ufw"}`, "target is required"},
		{"sec.firewall.takeover", `{"target":"pf","confirm":"TAKE OVER pf"}`, "target must be"},
		{"sec.firewall.forward.add", `{"backend":"pf","protocol":"tcp","public_port":80,"destination_ip":"10.0.0.1","destination_port":8080}`, "backend must be"},
		{"sec.firewall.forward.add", `{"backend":"ufw","protocol":"tcp","public_port":80,"destination_ip":"10.0.0.1","destination_port":8080}`, "backend must be"},
		{"sec.firewall.forward.add", `{"backend":"iptables","protocol":"sctp","public_port":80,"destination_ip":"10.0.0.1","destination_port":8080}`, "protocol must be"},
		{"sec.firewall.forward.add", `{"backend":"iptables","family":"ipv5","protocol":"tcp","public_port":80,"destination_ip":"10.0.0.1","destination_port":8080}`, "family must be"},
		{"sec.firewall.forward.add", `{"backend":"iptables","protocol":"tcp","public_port":80,"destination_ip":"bad","destination_port":8080}`, "destination_ip must be an IP"},
		{"sec.firewall.forward.add", `{"backend":"iptables","protocol":"tcp","public_port":80,"destination_ip":"10.0.0.1","destination_port":8080,"extra":1}`, "unknown field"},
		{"sec.firewall.enable", `{"backend":"pf","confirm":"ENABLE FIREWALL"}`, "backend must be"},
		{"sec.firewall.persist", `{"backend":"pf"}`, "backend must be"},
		{"sec.firewall.backend", `{}`, "mode must be"},
		{"sec.firewall.backend", `{"mode":"pf"}`, "mode must be"},
	}
	for _, tc := range bad {
		assertArgError(t, l, ts, tc.tool, tc.args, tc.want)
	}
}

func TestFirewallInvalidBoundsAndIDs(t *testing.T) {
	l := &fakeLink{}
	ts := firewallToolset(t, l)
	bad := []struct{ tool, args, want string }{
		{"sec.firewall.forward.add", `{"backend":"iptables","protocol":"tcp","public_port":0,"destination_ip":"10.0.0.1","destination_port":8080}`, "public_port must be"},
		{"sec.firewall.forward.add", `{"backend":"iptables","protocol":"tcp","public_port":65536,"destination_ip":"10.0.0.1","destination_port":8080}`, "public_port must be"},
		{"sec.firewall.forward.add", `{"backend":"iptables","protocol":"tcp","public_port":80,"destination_ip":"10.0.0.1","destination_port":0}`, "destination_port must be"},
		{"sec.firewall.forward.add", `{"backend":"iptables","protocol":"tcp","public_port":80,"destination_ip":"10.0.0.1","destination_port":70000}`, "destination_port must be"},
		{"sec.firewall.forward.add", `{"backend":"iptables","protocol":"tcp","public_port":80,"destination_ip":"","destination_port":8080}`, "destination_ip is required"},
		{"sec.firewall.forward.delete", `{"id":"short","confirm":"short"}`, "id must be 16 lowercase hex"},
		{"sec.firewall.forward.delete", `{"id":"0123456789ABCDEF","confirm":"0123456789ABCDEF"}`, "id must be 16 lowercase hex"},
		{"sec.firewall.forward.delete", `{"id":"0123456789abc/ef","confirm":"0123456789abc/ef"}`, "id must be 16 lowercase hex"},
		{"sec.firewall.forward.delete", `{"confirm":"x"}`, "id is required"},
		{"sec.firewall.forward.delete", `{"id":"0123456789abcdef","confirm":"0123456789abcdef","extra":1}`, "unknown field"},
		{"sec.firewall.enable", `{"confirm":"ENABLE FIREWALL","guard_ports":[0]}`, "guard_ports must be between 1 and 65535"},
		{"sec.firewall.enable", `{"confirm":"ENABLE FIREWALL","guard_ports":[65536]}`, "guard_ports must be between 1 and 65535"},
		{"sec.firewall.enable", `{"confirm":"ENABLE FIREWALL","guard_ports":[22,23,24,25,26,27,28,29,30]}`, "at most 8"},
		{"sec.firewall.takeover.preview", `{"target":"ufw","guard_ports":[0]}`, "guard_ports must be between 1 and 65535"},
		{"sec.firewall.ping", `{}`, "enabled is required"},
		{"sec.firewall.ping", `{"enabled":"yes"}`, "cannot unmarshal"},
		{"sec.firewall.ping", `{"enabled":true,"extra":1}`, "unknown field"},
	}
	for _, tc := range bad {
		assertArgError(t, l, ts, tc.tool, tc.args, tc.want)
	}
}
