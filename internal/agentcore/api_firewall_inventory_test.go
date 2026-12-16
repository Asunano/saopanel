package agentcore

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"saopanel/internal/firewallinventory"
)

type fakeFirewallInventory struct {
	inv       firewallinventory.Inventory
	err       error
	calls     int
	exportRes firewallinventory.ExportDoc
	scanRes   firewallinventory.PortScan
	syncRes   firewallinventory.SyncReport
	exportAll bool
}

func (f *fakeFirewallInventory) Inspect(context.Context) (firewallinventory.Inventory, error) {
	f.calls++
	return f.inv, f.err
}

func (f *fakeFirewallInventory) InspectStatus(context.Context) (firewallinventory.Inventory, error) {
	f.calls++
	return f.inv, f.err
}

func (f *fakeFirewallInventory) Export(_ context.Context, includeAll bool) (firewallinventory.ExportDoc, error) {
	f.exportAll = includeAll
	return f.exportRes, f.err
}

func (f *fakeFirewallInventory) Scan(context.Context) (firewallinventory.PortScan, error) {
	return f.scanRes, f.err
}

func (f *fakeFirewallInventory) Sync(context.Context) (firewallinventory.SyncReport, error) {
	return f.syncRes, f.err
}

func TestAPIFirewallInventoryRoute(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	fake := &fakeFirewallInventory{inv: firewallinventory.NewInventory(apiTestNow, "test-host")}
	fake.inv.Available = true
	fake.inv.Mode = firewallinventory.ModeAuto
	fake.inv.Selected = "iptables"
	fake.inv.Backends = append(fake.inv.Backends, firewallinventory.Backend{
		Name: "iptables", Family: "ipv4", Installed: true, Active: true,
	})
	fake.inv.Rules = append(fake.inv.Rules, firewallinventory.Rule{
		Ref: "iptables:filter:INPUT:1", Backend: "iptables", Family: "ipv4",
		Table: "filter", Chain: "INPUT", Direction: "in", Action: "allow",
		Protocol: "tcp", Ports: "22",
	})
	s.firewallInventory = fake

	rec := apiDo(t, s, http.MethodGet, apiPathFirewallInventory, apiTestToken, "req_fw_inv_0001")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	env := envelopeOf(t, rec)
	inv := dataAs[firewallinventory.Inventory](t, env)
	if inv.SchemaVersion != firewallinventory.SchemaVersion || !inv.Available ||
		inv.Selected != "iptables" || len(inv.Rules) != 1 {
		t.Fatalf("inventory = %+v", inv)
	}
	if fake.calls != 1 {
		t.Fatalf("service calls = %d, want 1", fake.calls)
	}

	if rec := apiDo(t, s, http.MethodPost, apiPathFirewallInventory, apiTestToken, ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", rec.Code)
	}
	if rec := apiDo(t, s, http.MethodGet, apiPathFirewallInventory+"/extra", apiTestToken, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("deeper path status = %d, want 404", rec.Code)
	}
}

func TestAPIFirewallInventoryUnavailable(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	s.firewallInventory = nil
	rec := apiDo(t, s, http.MethodGet, apiPathFirewallInventory, apiTestToken, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body)
	}
	env := envelopeOf(t, rec)
	if env.Error == nil || env.Error.Code != codeFirewallInventoryUnavailable {
		t.Fatalf("error = %+v", env.Error)
	}
}

func TestAPIFirewallInventoryReadFailure(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	s.firewallInventory = &fakeFirewallInventory{err: errors.New("boom")}
	rec := apiDo(t, s, http.MethodGet, apiPathFirewallInventory, apiTestToken, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}
