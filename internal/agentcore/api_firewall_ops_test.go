package agentcore

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/firewallinventory"
	"saopanel/internal/firewallrules"
)

func TestAPIFirewallEnableDisableAndPing(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	fake := &fakeFirewallRules{toggleRes: firewallrules.ToggleResult{
		SchemaVersion: 1, Backend: "ufw", Action: "enable", Enabled: true,
		Changed: true, GuardPorts: []int{22, 8443}, SnapshotPath: "/snap/ufw",
	}}
	s.firewallRules = fake
	rec := firewallDo(t, s, http.MethodPost, apiPathFirewallEnable, map[string]any{
		"backend": "ufw", "confirm": firewallrules.ConfirmEnable,
		"guard_ports": []int{22, 8443},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("enable = %d: %s", rec.Code, rec.Body)
	}
	if fake.toggleReq.Backend != "ufw" || fake.toggleReq.Confirm != firewallrules.ConfirmEnable {
		t.Fatalf("request = %+v", fake.toggleReq)
	}
	res := dataAs[firewallrules.ToggleResult](t, envelopeOf(t, rec))
	if res.Backend != "ufw" || !res.Changed || res.SnapshotPath != "/snap/ufw" {
		t.Fatalf("result = %+v", res)
	}

	rec = firewallDo(t, s, http.MethodPost, apiPathFirewallDisable, map[string]any{
		"backend": "ufw", "confirm": firewallrules.ConfirmDisable,
	})
	if rec.Code != http.StatusOK || fake.toggleReq.Confirm != firewallrules.ConfirmDisable {
		t.Fatalf("disable = %d req=%+v", rec.Code, fake.toggleReq)
	}

	enabled := true
	fake.pingRes = firewallrules.PingResult{SchemaVersion: 1, Enabled: true,
		Persist: firewallrules.SysctlPersist{Attempted: true, Saved: true}}
	rec = firewallDo(t, s, http.MethodPost, apiPathFirewallPing, map[string]any{"enabled": enabled})
	if rec.Code != http.StatusOK || fake.pingReq.Enabled == nil || !*fake.pingReq.Enabled {
		t.Fatalf("ping = %d req=%+v", rec.Code, fake.pingReq)
	}
}

func TestAPIFirewallBackendSwitch(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	fake := &fakeFirewallRules{switchRes: firewallrules.BackendSwitchResult{
		SchemaVersion: 1, Previous: "auto", Mode: "iptables",
	}}
	s.firewallRules = fake
	rec := firewallDo(t, s, http.MethodPost, apiPathFirewallBackendSwitch,
		map[string]any{"mode": "iptables"})
	if rec.Code != http.StatusOK || fake.switchReq.Mode != "iptables" {
		t.Fatalf("switch = %d req=%+v", rec.Code, fake.switchReq)
	}
	res := dataAs[firewallrules.BackendSwitchResult](t, envelopeOf(t, rec))
	if res.Mode != "iptables" || res.HostChanged {
		t.Fatalf("result = %+v", res)
	}
}

func TestAPIFirewallPersistStatusAndExport(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	s.firewallRules = &fakeFirewallRules{statusRes: firewallrules.PersistStatusResponse{
		SchemaVersion: 1,
		LastSave: &firewallrules.PersistStatus{Backend: "iptables", Saved: true,
			Tool: "iptables-save"},
		Backends: []firewallrules.PersistBackend{{Backend: "iptables", Available: true}},
	}}
	rec := apiDo(t, s, http.MethodGet, apiPathFirewallPersist, apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("persist status = %d: %s", rec.Code, rec.Body)
	}
	status := dataAs[firewallrules.PersistStatusResponse](t, envelopeOf(t, rec))
	if status.LastSave == nil || !status.LastSave.Saved {
		t.Fatalf("status = %+v", status)
	}

	inv := &fakeFirewallInventory{exportRes: firewallinventory.ExportDoc{
		Format: firewallinventory.ExportFormat, SchemaVersion: 1,
		Rules: []firewallinventory.ExportRule{{Marker: "saopanel:0123456789abcdef",
			Managed: true, Backend: "iptables"}},
	}}
	s.firewallInventory = inv
	rec = apiDo(t, s, http.MethodGet, apiPathFirewallExport+"?include_all=true", apiTestToken, "")
	if rec.Code != http.StatusOK || !inv.exportAll {
		t.Fatalf("export = %d includeAll=%v: %s", rec.Code, inv.exportAll, rec.Body)
	}
	doc := dataAs[firewallinventory.ExportDoc](t, envelopeOf(t, rec))
	if doc.Format != firewallinventory.ExportFormat || len(doc.Rules) != 1 {
		t.Fatalf("doc = %+v", doc)
	}
	if rec := apiDo(t, s, http.MethodGet, apiPathFirewallExport+"?include_all=maybe",
		apiTestToken, ""); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad include_all = %d", rec.Code)
	}
}

func TestAPIFirewallScanSyncAndImportPreview(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	inv := &fakeFirewallInventory{
		scanRes: firewallinventory.PortScan{SchemaVersion: 1, Available: true,
			Listeners: []firewallinventory.PortListener{{Protocol: "tcp", Port: 22}}},
		syncRes: firewallinventory.SyncReport{SchemaVersion: 1,
			Markers: []firewallinventory.ManagedMarker{{Marker: "saopanel:0123456789abcdef"}}},
	}
	s.firewallInventory = inv
	for _, path := range []string{apiPathFirewallScan, apiPathFirewallSync} {
		rec := firewallDo(t, s, http.MethodPost, path, map[string]any{})
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d: %s", path, rec.Code, rec.Body)
		}
	}
	scan := dataAs[firewallinventory.PortScan](t, envelopeOf(t,
		firewallDo(t, s, http.MethodPost, apiPathFirewallScan, map[string]any{})))
	if len(scan.Listeners) != 1 || scan.Listeners[0].Port != 22 {
		t.Fatalf("scan = %+v", scan)
	}

	fake := &fakeFirewallRules{previewRes: firewallrules.ImportPreviewResult{
		SchemaVersion: 1, Format: firewallrules.ImportFormat, Valid: true,
		Summary: firewallrules.ImportSummary{Create: 1},
	}}
	s.firewallRules = fake
	body := map[string]any{"format": firewallrules.ImportFormat,
		"rules": []any{map[string]any{"marker": "saopanel:0123456789abcdef"}}}
	rec := firewallDo(t, s, http.MethodPost, apiPathFirewallImportPreview, body)
	if rec.Code != http.StatusOK || fake.previewReq.Format != firewallrules.ImportFormat {
		t.Fatalf("preview = %d req=%+v: %s", rec.Code, fake.previewReq, rec.Body)
	}
}

func TestAPIFirewallImportApply(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	fake := &fakeFirewallRules{importRes: firewallrules.ImportResult{
		SchemaVersion: 1, Format: firewallrules.ImportFormat, Backend: "iptables",
		Summary: firewallrules.ImportSummary{Created: 2},
	}}
	s.firewallRules = fake
	rec := firewallDo(t, s, http.MethodPost, apiPathFirewallImport, map[string]any{
		"format": firewallrules.ImportFormat, "backend": "iptables",
		"confirm": firewallrules.ConfirmImport,
		"rules":   []any{map[string]any{"marker": "saopanel:0123456789abcdef"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("import = %d: %s", rec.Code, rec.Body)
	}
	if fake.importReq.Format != firewallrules.ImportFormat ||
		fake.importReq.Confirm != firewallrules.ConfirmImport {
		t.Fatalf("request = %+v", fake.importReq)
	}
	// Unknown fields are rejected by the strict import decoder.
	bad := map[string]any{"format": firewallrules.ImportFormat,
		"rules": []any{map[string]any{"marker": "saopanel:0123456789abcdef"}},
		"argv":  []string{"iptables", "-F"},
	}
	if rec := firewallDo(t, s, http.MethodPost, apiPathFirewallImport, bad); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown field = %d: %s", rec.Code, rec.Body)
	}
}

func TestAPIFirewallOperationGates(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	s.firewallRules = &fakeFirewallRules{}
	for _, tc := range []struct {
		method, path, allow string
	}{
		{http.MethodGet, apiPathFirewallEnable, http.MethodPost},
		{http.MethodGet, apiPathFirewallScan, http.MethodPost},
		{http.MethodPost, apiPathFirewallExport, http.MethodGet},
		{http.MethodPut, apiPathFirewallPersist, http.MethodPost},
	} {
		rec := firewallDo(t, s, tc.method, tc.path, nil)
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != tc.allow {
			t.Fatalf("%s %s = %d Allow=%q", tc.method, tc.path, rec.Code,
				rec.Header().Get("Allow"))
		}
	}
	if rec := apiDo(t, s, http.MethodGet, apiPathFirewallEnable+"/extra", apiTestToken, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("deeper path = %d", rec.Code)
	}
	s.firewallRules = nil
	rec := firewallDo(t, s, http.MethodPost, apiPathFirewallEnable, map[string]any{})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil service = %d", rec.Code)
	}
}

func TestAPIFirewallCapabilitiesReflectPersistedMode(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	state := newFirewallStateStore(t.TempDir(), s.now)
	if _, _, err := state.SetMode("ufw"); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	s.firewallState = state
	rec := apiDo(t, s, http.MethodGet, apiPathFirewallCapabilities, apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("capabilities = %d: %s", rec.Code, rec.Body)
	}
	caps := dataAs[firewallrules.Capabilities](t, envelopeOf(t, rec))
	if caps.ConfiguredMode != "ufw" || caps.ManagementBackend != "ufw" ||
		!caps.Writes["enable"] || !caps.Reads["scan"] || !caps.Writes["import"] {
		t.Fatalf("capabilities = %+v", caps)
	}
	if caps.Confirms["enable"] != firewallrules.ConfirmEnable {
		t.Fatalf("confirms = %+v", caps.Confirms)
	}
}

func TestFirewallTypedConfirmPhrases(t *testing.T) {
	cases := []struct {
		tool   string
		phrase string
	}{
		{apiToolFirewallEnable, firewallrules.ConfirmEnable},
		{apiToolFirewallDisable, firewallrules.ConfirmDisable},
		{apiToolFirewallImport, firewallrules.ConfirmImport},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodPost, "/v1/firewall/x", nil)
		rec := httptest.NewRecorder()
		if requireToolConfirm(rec, req, tc.tool, nil, "rid") {
			t.Fatalf("%s accepted an empty body", tc.tool)
		}
		if !strings.Contains(rec.Body.String(), "confirm_required") {
			t.Fatalf("%s body = %s", tc.tool, rec.Body)
		}
		wrong, _ := json.Marshal(map[string]string{"confirm": "NOPE"})
		req = httptest.NewRequest(http.MethodPost, "/v1/firewall/x", bytes.NewReader(wrong))
		rec = httptest.NewRecorder()
		if requireToolConfirm(rec, req, tc.tool, wrong, "rid") ||
			!strings.Contains(rec.Body.String(), "confirm_mismatch") {
			t.Fatalf("%s wrong body = %s", tc.tool, rec.Body)
		}
		right, _ := json.Marshal(map[string]string{"confirm": tc.phrase})
		req = httptest.NewRequest(http.MethodPost, "/v1/firewall/x", bytes.NewReader(right))
		if !requireToolConfirm(httptest.NewRecorder(), req, tc.tool, right, "rid") {
			t.Fatalf("%s rejected the typed phrase", tc.tool)
		}
	}
}
