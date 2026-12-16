package agentcore

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"saopanel/internal/firewallrules"
)

type fakeFirewallRules struct {
	addReq     firewallrules.AddRuleRequest
	addRes     firewallrules.AddRuleResult
	addErr     error
	deleteID   string
	delRes     firewallrules.DeleteResult
	delErr     error
	fwdReq     firewallrules.AddForwardRequest
	fwdRes     firewallrules.AddForwardResult
	fwdErr     error
	delFwdID   string
	persistReq firewallrules.PersistRequest
	persistRes firewallrules.PersistResponse
	persistErr error

	toggleReq   firewallrules.ToggleRequest
	toggleRes   firewallrules.ToggleResult
	toggleErr   error
	pingReq     firewallrules.PingRequest
	pingRes     firewallrules.PingResult
	pingErr     error
	switchReq   firewallrules.BackendSwitchRequest
	switchRes   firewallrules.BackendSwitchResult
	switchErr   error
	statusRes   firewallrules.PersistStatusResponse
	statusErr   error
	previewReq  firewallrules.ImportRequest
	previewRes  firewallrules.ImportPreviewResult
	previewErr  error
	importReq   firewallrules.ImportRequest
	importRes   firewallrules.ImportResult
	importErr   error
	takeoverReq firewallrules.TakeoverRequest
	takeoverPre firewallrules.TakeoverPreviewResult
	takeoverRes firewallrules.TakeoverResult
	takeoverErr error
}

func (f *fakeFirewallRules) AddRule(_ context.Context, req firewallrules.AddRuleRequest) (firewallrules.AddRuleResult, error) {
	f.addReq = req
	return f.addRes, f.addErr
}

func (f *fakeFirewallRules) DeleteRule(_ context.Context, id string) (firewallrules.DeleteResult, error) {
	f.deleteID = id
	return f.delRes, f.delErr
}

func (f *fakeFirewallRules) AddForward(_ context.Context, req firewallrules.AddForwardRequest) (firewallrules.AddForwardResult, error) {
	f.fwdReq = req
	return f.fwdRes, f.fwdErr
}

func (f *fakeFirewallRules) DeleteForward(_ context.Context, id string) (firewallrules.DeleteResult, error) {
	f.delFwdID = id
	return f.delRes, f.delErr
}

func (f *fakeFirewallRules) Persist(_ context.Context, req firewallrules.PersistRequest) (firewallrules.PersistResponse, error) {
	f.persistReq = req
	return f.persistRes, f.persistErr
}

func (f *fakeFirewallRules) Enable(_ context.Context, req firewallrules.ToggleRequest) (firewallrules.ToggleResult, error) {
	f.toggleReq = req
	return f.toggleRes, f.toggleErr
}

func (f *fakeFirewallRules) Disable(_ context.Context, req firewallrules.ToggleRequest) (firewallrules.ToggleResult, error) {
	f.toggleReq = req
	return f.toggleRes, f.toggleErr
}

func (f *fakeFirewallRules) Ping(_ context.Context, req firewallrules.PingRequest) (firewallrules.PingResult, error) {
	f.pingReq = req
	return f.pingRes, f.pingErr
}

func (f *fakeFirewallRules) SwitchBackend(_ context.Context, req firewallrules.BackendSwitchRequest) (firewallrules.BackendSwitchResult, error) {
	f.switchReq = req
	return f.switchRes, f.switchErr
}

func (f *fakeFirewallRules) PersistStatus(context.Context) (firewallrules.PersistStatusResponse, error) {
	return f.statusRes, f.statusErr
}

func (f *fakeFirewallRules) PreviewImport(_ context.Context, req firewallrules.ImportRequest) (firewallrules.ImportPreviewResult, error) {
	f.previewReq = req
	return f.previewRes, f.previewErr
}

func (f *fakeFirewallRules) ApplyImport(_ context.Context, req firewallrules.ImportRequest) (firewallrules.ImportResult, error) {
	f.importReq = req
	return f.importRes, f.importErr
}

func (f *fakeFirewallRules) PreviewTakeover(_ context.Context, req firewallrules.TakeoverRequest) (firewallrules.TakeoverPreviewResult, error) {
	f.takeoverReq = req
	return f.takeoverPre, f.takeoverErr
}

func (f *fakeFirewallRules) Takeover(_ context.Context, req firewallrules.TakeoverRequest) (firewallrules.TakeoverResult, error) {
	f.takeoverReq = req
	return f.takeoverRes, f.takeoverErr
}

func firewallDo(t *testing.T, s *APIServer, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestAPIFirewallCapabilities(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	rec := apiDo(t, s, http.MethodGet, apiPathFirewallCapabilities, apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	caps := dataAs[firewallrules.Capabilities](t, envelopeOf(t, rec))
	if !caps.Writes["rules"] || !caps.Writes["forwards"] || !caps.Writes["persist"] {
		t.Fatalf("writes = %+v", caps.Writes)
	}
	if caps.MaxExpansion != firewallrules.MaxExpansion {
		t.Fatalf("max_expansion = %d", caps.MaxExpansion)
	}
}

func TestAPIFirewallRuleAdd(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	fake := &fakeFirewallRules{addRes: firewallrules.AddRuleResult{
		SchemaVersion: firewallrules.SchemaVersion, ID: "0123456789abcdef",
		Marker: "saopanel:0123456789abcdef", Backend: "ufw", Count: 2,
	}}
	s.firewallRules = fake
	rec := firewallDo(t, s, http.MethodPost, apiPathFirewallRules, map[string]any{
		"backend": "ufw", "family": "both", "direction": "in", "action": "allow",
		"protocol": "tcp", "ports": "80,443", "sources": []string{}, "note": "web",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if fake.addReq.Backend != "ufw" || fake.addReq.Note != "web" {
		t.Fatalf("request = %+v", fake.addReq)
	}
	res := dataAs[firewallrules.AddRuleResult](t, envelopeOf(t, rec))
	if res.ID != "0123456789abcdef" || res.Count != 2 {
		t.Fatalf("result = %+v", res)
	}
}

func TestAPIFirewallRuleAddRejectsUnknownField(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	s.firewallRules = &fakeFirewallRules{}
	rec := firewallDo(t, s, http.MethodPost, apiPathFirewallRules, map[string]any{
		"backend": "ufw", "family": "ipv4", "direction": "in", "action": "allow",
		"protocol": "tcp", "ports": "80", "argv": []string{"ufw", "reset"},
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422: %s", rec.Code, rec.Body)
	}
}

func TestAPIFirewallRuleDelete(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	fake := &fakeFirewallRules{delRes: firewallrules.DeleteResult{
		SchemaVersion: firewallrules.SchemaVersion, ID: "0123456789abcdef", Deleted: 3,
	}}
	s.firewallRules = fake
	rec := firewallDo(t, s, http.MethodDelete,
		apiPathFirewallRules+"/0123456789abcdef?confirm=0123456789abcdef", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if fake.deleteID != "0123456789abcdef" {
		t.Fatalf("id = %q", fake.deleteID)
	}
	if rec := firewallDo(t, s, http.MethodDelete,
		apiPathFirewallRules+"/not-an-id?confirm=not-an-id", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("bad id status = %d, want 404", rec.Code)
	}
}

func TestAPIFirewallForwardAndPersist(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	fake := &fakeFirewallRules{
		fwdRes: firewallrules.AddForwardResult{
			SchemaVersion: firewallrules.SchemaVersion, ID: "fedcba9876543210",
			PublicPort: 8080, DestinationIP: "10.0.0.5", Count: 1,
		},
		persistRes: firewallrules.PersistResponse{
			SchemaVersion: firewallrules.SchemaVersion, Backend: "iptables",
			Persist: firewallrules.PersistResult{Attempted: true, Saved: true},
		},
	}
	s.firewallRules = fake
	rec := firewallDo(t, s, http.MethodPost, apiPathFirewallForwards, map[string]any{
		"backend": "iptables", "protocol": "tcp", "public_port": 8080,
		"destination_ip": "10.0.0.5", "destination_port": 80,
	})
	if rec.Code != http.StatusOK || fake.fwdReq.PublicPort != 8080 {
		t.Fatalf("forward status = %d req = %+v", rec.Code, fake.fwdReq)
	}
	rec = firewallDo(t, s, http.MethodPost, apiPathFirewallPersist,
		map[string]any{"backend": "iptables"})
	if rec.Code != http.StatusOK || fake.persistReq.Backend != "iptables" {
		t.Fatalf("persist status = %d req = %+v", rec.Code, fake.persistReq)
	}
}

func TestAPIFirewallMethodAndServiceGates(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	s.firewallRules = &fakeFirewallRules{}
	cases := []struct{ method, path, allow string }{
		{http.MethodGet, apiPathFirewallRules, http.MethodPost},
		{http.MethodGet, apiPathFirewallForwards, http.MethodPost},
		{http.MethodPut, apiPathFirewallPersist, http.MethodPost},
		{http.MethodPost, apiPathFirewallRules + "/0123456789abcdef", http.MethodDelete},
	}
	for _, tc := range cases {
		rec := firewallDo(t, s, tc.method, tc.path, nil)
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != tc.allow {
			t.Fatalf("%s %s = %d Allow=%q", tc.method, tc.path, rec.Code,
				rec.Header().Get("Allow"))
		}
	}

	s.firewallRules = nil
	rec := firewallDo(t, s, http.MethodPost, apiPathFirewallPersist,
		map[string]any{"backend": "ufw"})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil service = %d, want 503", rec.Code)
	}
	env := envelopeOf(t, rec)
	if env.Error == nil || env.Error.Code != codeFirewallRulesUnavailable {
		t.Fatalf("error = %+v", env.Error)
	}
}

func TestAPIFirewallServiceErrorMapping(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	s.firewallRules = &fakeFirewallRules{addErr: &firewallrules.Error{
		CodeName: firewallrules.CodeNotFound, Msg: "missing",
	}}
	rec := firewallDo(t, s, http.MethodPost, apiPathFirewallRules, map[string]any{
		"backend": "ufw", "family": "ipv4", "direction": "in", "action": "allow",
		"protocol": "tcp", "ports": "80",
	})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body)
	}
	env := envelopeOf(t, rec)
	if env.Error == nil || env.Error.Code != firewallrules.CodeNotFound {
		t.Fatalf("error = %+v", env.Error)
	}
}

func TestFirmwareDeleteConfirm(t *testing.T) {
	cases := []struct {
		path    string
		confirm string
		want    int
	}{
		{apiPathFirewallRules + "/0123456789abcdef", "", 422},
		{apiPathFirewallRules + "/0123456789abcdef", "fedcba9876543210", 422},
		{apiPathFirewallRules + "/0123456789abcdef", "0123456789abcdef", 0},
		{apiPathFirewallForwards + "/0123456789abcdef", "0123456789abcdef", 0},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodDelete, tc.path+"?confirm="+tc.confirm, nil)
		req.Header.Set("Authorization", "Bearer "+apiTestToken)
		rec := httptest.NewRecorder()
		prefix := apiPathFirewallRules + "/"
		if len(tc.path) >= len(apiPathFirewallForwards) &&
			tc.path[:len(apiPathFirewallForwards)] == apiPathFirewallForwards {
			prefix = apiPathFirewallForwards + "/"
		}
		got := requireFirewallDeleteConfirm(rec, req, prefix, "rid")
		if tc.want != 0 {
			if got || rec.Code != tc.want {
				t.Fatalf("%s confirm=%q got=%v code=%d", tc.path, tc.confirm, got, rec.Code)
			}
		} else if !got {
			t.Fatalf("%s confirm=%q rejected: %s", tc.path, tc.confirm, rec.Body)
		}
	}
}
