package agentcore

// P13-1: the read-only host firewall inventory. Unlike /v1/security/firewall,
// which answers the ufw write manager's "can I write?" question, this route
// reports every detected backend and its runtime rules even when ufw is absent.
// It runs fixed read-only argv through internal/firewallinventory and has no
// approval token because it changes nothing.

import (
	"context"
	"net/http"
	"strings"

	"saopanel/internal/firewallinventory"
	"saopanel/pkg/agentapi"
)

const (
	apiPathFirewallInventory = "/v1/firewall/inventory"
	// codeFirewallInventoryUnavailable is the fail-closed answer when the
	// service was not wired; an unreadable backend is data, not this code.
	codeFirewallInventoryUnavailable = "firewall_inventory_unavailable"
)

// firewallInventoryService is the HTTP-facing subset; tests inject a fake
// instead of running host commands.
type firewallInventoryService interface {
	Inspect(context.Context) (firewallinventory.Inventory, error)
	InspectStatus(context.Context) (firewallinventory.Inventory, error)
	Export(context.Context, bool) (firewallinventory.ExportDoc, error)
	Scan(context.Context) (firewallinventory.PortScan, error)
	Sync(context.Context) (firewallinventory.SyncReport, error)
}

// routeFirewallInventory owns the P13-1 inventory read. Every other
// /v1/firewall path goes to the P13-2 rule surface; a path neither claims stays
// 404 so it cannot fall into another handler.
func (s *APIServer) routeFirewallInventory(w http.ResponseWriter, r *http.Request, rid string) bool {
	p := r.URL.Path
	switch {
	case p == apiPathFirewallInventory:
		if !requireGET(w, r, rid) {
			return true
		}
		s.handleFirewallInventory(w, r, rid)
		return true
	case p == "/v1/firewall" || strings.HasPrefix(p, "/v1/firewall/"):
		if s.routeFirewallRules(w, r, rid) {
			return true
		}
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
		return true
	default:
		return false
	}
}

func (s *APIServer) handleFirewallInventory(w http.ResponseWriter, r *http.Request, rid string) {
	if s.firewallInventory == nil {
		writeAPIError(w, http.StatusServiceUnavailable, codeFirewallInventoryUnavailable,
			"the firewall inventory service is not wired", rid)
		return
	}
	inv, err := s.firewallInventory.InspectStatus(r.Context())
	if err != nil {
		writeAPIError(w, http.StatusServiceUnavailable, codeFirewallInventoryUnavailable,
			"the firewall inventory could not be read", rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: inv, RequestID: rid})
}
