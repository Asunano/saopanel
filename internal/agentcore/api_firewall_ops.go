package agentcore

// P13-3/P13-4 HTTP surface: enable/disable, ping, management-backend
// selection, persistence status, scan/sync and import. The write routes spend
// an approval token; scan, sync, export and import preview are read-shaped and
// do not. Every handler reaches only the firewallrules/firewallinventory
// services, whose argv allowlists live beside their commands.

import (
	"bytes"
	"io"
	"net/http"

	"saopanel/internal/firewallrules"
	"saopanel/pkg/agentapi"
)

const (
	apiPathFirewallEnable        = "/v1/firewall/enable"
	apiPathFirewallDisable       = "/v1/firewall/disable"
	apiPathFirewallPing          = "/v1/firewall/ping"
	apiPathFirewallBackendSwitch = "/v1/firewall/backend/switch"
	apiPathFirewallScan          = "/v1/firewall/scan"
	apiPathFirewallSync          = "/v1/firewall/sync"
	apiPathFirewallExport        = "/v1/firewall/export"
	apiPathFirewallImport        = "/v1/firewall/import"
	apiPathFirewallImportPreview = "/v1/firewall/import/preview"

	apiToolFirewallEnable        = "firewall.enable"
	apiToolFirewallDisable       = "firewall.disable"
	apiToolFirewallPing          = "firewall.ping"
	apiToolFirewallBackendSwitch = "firewall.backend.switch"
	apiToolFirewallImport        = "firewall.import"
)

func init() {
	writeToolMethod[apiToolFirewallEnable] = http.MethodPost
	writeToolMethod[apiToolFirewallDisable] = http.MethodPost
	writeToolMethod[apiToolFirewallPing] = http.MethodPost
	writeToolMethod[apiToolFirewallBackendSwitch] = http.MethodPost
	writeToolMethod[apiToolFirewallImport] = http.MethodPost
}

// routeFirewallOperations owns the P13-3/P13-4 paths after the P13-1/P13-2
// switch declined them. A path this table does not know stays 404.
func (s *APIServer) routeFirewallOperations(w http.ResponseWriter, r *http.Request, rid string) bool {
	switch r.URL.Path {
	case apiPathFirewallExport:
		if !requireGET(w, r, rid) {
			return true
		}
		s.handleFirewallExport(w, r, rid)
	case apiPathFirewallPersist:
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			s.handleFirewallPersistStatus(w, r, rid)
		} else {
			s.runWrite(w, r, apiToolFirewallPersist, rid, s.handleFirewallPersist)
		}
	case apiPathFirewallScan, apiPathFirewallSync, apiPathFirewallImportPreview:
		if !requirePOST(w, r, rid) {
			return true
		}
		s.handleFirewallReadPost(w, r, rid)
	case apiPathFirewallEnable:
		s.runWrite(w, r, apiToolFirewallEnable, rid, s.handleFirewallEnable)
	case apiPathFirewallDisable:
		s.runWrite(w, r, apiToolFirewallDisable, rid, s.handleFirewallDisable)
	case apiPathFirewallPing:
		s.runWrite(w, r, apiToolFirewallPing, rid, s.handleFirewallPing)
	case apiPathFirewallBackendSwitch:
		s.runWrite(w, r, apiToolFirewallBackendSwitch, rid, s.handleFirewallBackendSwitch)
	case apiPathFirewallImport:
		s.runWrite(w, r, apiToolFirewallImport, rid, s.handleFirewallImport)
	case apiPathFirewallTakeoverPreview, apiPathFirewallTakeover:
		return s.routeFirewallTakeover(w, r, rid)
	default:
		return false
	}
	return true
}

func (s *APIServer) firewallCapabilities() firewallrules.Capabilities {
	mode := "auto"
	if s.firewallState != nil {
		mode = s.firewallState.Mode()
	}
	return firewallrules.BuildCapabilitiesFor(mode)
}

func requirePOST(w http.ResponseWriter, r *http.Request, rid string) bool {
	if r.Method == http.MethodPost {
		return true
	}
	w.Header().Set("Allow", http.MethodPost)
	writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed",
		"only POST is supported here", rid)
	return false
}

func (s *APIServer) handleFirewallEnable(w http.ResponseWriter, r *http.Request, rid string) {
	svc, ok := s.firewallRulesServiceOr503(w, rid)
	if !ok {
		return
	}
	var req firewallrules.ToggleRequest
	if !decodeSecurityJSON(w, r, rid, &req) {
		return
	}
	res, err := svc.Enable(r.Context(), req)
	if err != nil {
		writeFirewallRulesError(w, err, rid)
		return
	}
	s.emitActionAudit(r, "firewall.enable", apiToolFirewallEnable, res.Backend,
		map[string]any{"changed": res.Changed, "guard_ports": res.GuardPorts,
			"snapshot": res.SnapshotPath})
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

func (s *APIServer) handleFirewallDisable(w http.ResponseWriter, r *http.Request, rid string) {
	svc, ok := s.firewallRulesServiceOr503(w, rid)
	if !ok {
		return
	}
	var req firewallrules.ToggleRequest
	if !decodeSecurityJSON(w, r, rid, &req) {
		return
	}
	res, err := svc.Disable(r.Context(), req)
	if err != nil {
		writeFirewallRulesError(w, err, rid)
		return
	}
	s.emitActionAudit(r, "firewall.disable", apiToolFirewallDisable, res.Backend,
		map[string]any{"changed": res.Changed, "snapshot": res.SnapshotPath})
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

func (s *APIServer) handleFirewallPing(w http.ResponseWriter, r *http.Request, rid string) {
	svc, ok := s.firewallRulesServiceOr503(w, rid)
	if !ok {
		return
	}
	var req firewallrules.PingRequest
	if !decodeSecurityJSON(w, r, rid, &req) {
		return
	}
	res, err := svc.Ping(r.Context(), req)
	if err != nil {
		writeFirewallRulesError(w, err, rid)
		return
	}
	s.emitActionAudit(r, "firewall.ping", apiToolFirewallPing, "host",
		map[string]any{"enabled": res.Enabled, "persisted": res.Persist.Saved})
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

func (s *APIServer) handleFirewallBackendSwitch(w http.ResponseWriter, r *http.Request, rid string) {
	svc, ok := s.firewallRulesServiceOr503(w, rid)
	if !ok {
		return
	}
	var req firewallrules.BackendSwitchRequest
	if !decodeSecurityJSON(w, r, rid, &req) {
		return
	}
	res, err := svc.SwitchBackend(r.Context(), req)
	if err != nil {
		writeFirewallRulesError(w, err, rid)
		return
	}
	s.emitActionAudit(r, "firewall.backend.switch", apiToolFirewallBackendSwitch,
		res.Mode, map[string]any{"previous": res.Previous, "host_changed": false})
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

func (s *APIServer) handleFirewallPersistStatus(w http.ResponseWriter, r *http.Request, rid string) {
	svc, ok := s.firewallRulesServiceOr503(w, rid)
	if !ok {
		return
	}
	res, err := svc.PersistStatus(r.Context())
	if err != nil {
		writeFirewallRulesError(w, err, rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

func (s *APIServer) handleFirewallImport(w http.ResponseWriter, r *http.Request, rid string) {
	svc, ok := s.firewallRulesServiceOr503(w, rid)
	if !ok {
		return
	}
	var req firewallrules.ImportRequest
	if !decodeFirewallImportJSON(w, r, rid, &req) {
		return
	}
	res, err := svc.ApplyImport(r.Context(), req)
	if err != nil {
		writeFirewallRulesError(w, err, rid)
		return
	}
	s.emitActionAudit(r, "firewall.import", apiToolFirewallImport, res.Backend,
		map[string]any{"created": res.Summary.Created, "skipped": res.Summary.Skipped,
			"persisted": res.Persist.Saved})
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

// handleFirewallReadPost serves the three POST routes with read semantics. They
// take no approval token because they write nothing; the body is still bounded.
func (s *APIServer) handleFirewallReadPost(w http.ResponseWriter, r *http.Request, rid string) {
	switch r.URL.Path {
	case apiPathFirewallScan:
		s.handleFirewallScan(w, r, rid)
	case apiPathFirewallSync:
		s.handleFirewallSync(w, r, rid)
	case apiPathFirewallImportPreview:
		s.handleFirewallImportPreview(w, r, rid)
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	}
}

func (s *APIServer) handleFirewallScan(w http.ResponseWriter, r *http.Request, rid string) {
	if s.firewallInventory == nil {
		writeAPIError(w, http.StatusServiceUnavailable, codeFirewallInventoryUnavailable,
			"the firewall inventory service is not wired", rid)
		return
	}
	res, err := s.firewallInventory.Scan(r.Context())
	if err != nil {
		writeAPIError(w, http.StatusServiceUnavailable, codeFirewallInventoryUnavailable,
			"the port scan could not be read", rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

func (s *APIServer) handleFirewallSync(w http.ResponseWriter, r *http.Request, rid string) {
	if s.firewallInventory == nil {
		writeAPIError(w, http.StatusServiceUnavailable, codeFirewallInventoryUnavailable,
			"the firewall inventory service is not wired", rid)
		return
	}
	res, err := s.firewallInventory.Sync(r.Context())
	if err != nil {
		writeAPIError(w, http.StatusServiceUnavailable, codeFirewallInventoryUnavailable,
			"the firewall sync could not be read", rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

func (s *APIServer) handleFirewallImportPreview(w http.ResponseWriter, r *http.Request, rid string) {
	svc, ok := s.firewallRulesServiceOr503(w, rid)
	if !ok {
		return
	}
	var req firewallrules.ImportRequest
	if !decodeFirewallImportJSON(w, r, rid, &req) {
		return
	}
	res, err := svc.PreviewImport(r.Context(), req)
	if err != nil {
		writeFirewallRulesError(w, err, rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

// handleFirewallExport is the GET read. include_all is a small closed flag.
func (s *APIServer) handleFirewallExport(w http.ResponseWriter, r *http.Request, rid string) {
	if s.firewallInventory == nil {
		writeAPIError(w, http.StatusServiceUnavailable, codeFirewallInventoryUnavailable,
			"the firewall inventory service is not wired", rid)
		return
	}
	includeAll, ok := includeAllQuery(w, r, rid)
	if !ok {
		return
	}
	res, err := s.firewallInventory.Export(r.Context(), includeAll)
	if err != nil {
		writeAPIError(w, http.StatusServiceUnavailable, codeFirewallInventoryUnavailable,
			"the firewall export could not be read", rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: res, RequestID: rid})
}

func includeAllQuery(w http.ResponseWriter, r *http.Request, rid string) (bool, bool) {
	switch r.URL.Query().Get("include_all") {
	case "", "0", "false":
		return false, true
	case "1", "true":
		return true, true
	default:
		writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid,
			"include_all must be true or false", rid)
		return false, false
	}
}

// decodeFirewallImportJSON allows a larger document than the 64 KiB security
// bodies while staying inside the server's 1 MiB request cap.
func decodeFirewallImportJSON(w http.ResponseWriter, r *http.Request, rid string, v any) bool {
	const max = 512 << 10
	raw, ok := readBoundedSecurityBody(w, r, rid, max)
	if !ok {
		return false
	}
	if err := decodeStrict(raw, v); err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid,
			"request body is not valid JSON", rid)
		return false
	}
	return true
}

func readBoundedSecurityBody(w http.ResponseWriter, r *http.Request, rid string,
	max int) ([]byte, bool) {
	if r.Body == nil {
		return nil, true
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, int64(max)+1))
	if err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid,
			"cannot read request body", rid)
		return nil, false
	}
	if len(raw) > max {
		writePayloadTooLarge(w, rid, "request body exceeds the import limit")
		return nil, false
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	return raw, true
}
