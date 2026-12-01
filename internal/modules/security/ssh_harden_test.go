package security

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/pkg/protocol"
)

type fakeSSHAgent struct {
	requests []protocol.SSHHardenRequest
	fn       func(protocol.SSHHardenRequest) (protocol.SSHHardenResult, error)
}

func (f *fakeSSHAgent) Call(_ context.Context, name string, raw json.RawMessage) (string, json.RawMessage, error) {
	if name != sshHardenTool {
		return "", nil, errors.New("unexpected tool " + name)
	}
	var req protocol.SSHHardenRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return "", nil, err
	}
	f.requests = append(f.requests, req)
	if f.fn != nil {
		res, err := f.fn(req)
		if err != nil {
			return "node-1", nil, err
		}
		out, _ := json.Marshal(res)
		return "node-1", out, nil
	}
	res := protocol.SSHHardenResult{
		Available: true, DryRun: req.DryRun, Hostname: "test-host",
		CurrentPorts: []int{22}, TargetPorts: []int{req.Port, 22},
		EscapePorts: []int{22}, Changed: true,
		PublicKey: protocol.SSHPublicKey{User: req.AdminUser, Found: true, Valid: true, Keys: 1},
	}
	out, _ := json.Marshal(res)
	return "node-1", out, nil
}

func postAdmin(path, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req.WithContext(approval.WithRole(req.Context(), "admin"))
}

func TestSSHHardenHTTPRequiresAdmin(t *testing.T) {
	m := testModule(t)
	req := httptest.NewRequest(http.MethodPost, "/ssh/harden?dry_run=1",
		strings.NewReader(`{"port":2222,"disable_password":true,"admin_user":"deploy"}`))
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), CodeAdminRequired) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestSSHHardenDryRunDoesNotNeedConfirm(t *testing.T) {
	m := testModule(t)
	agent := &fakeSSHAgent{}
	m.SetAgent(agent)
	body := `{"port":2222,"disable_root":true,"admin_user":"deploy"}`
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, postAdmin("/ssh/harden?dry_run=1", body))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got protocol.SSHHardenResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.DryRun || got.NodeID != "node-1" || got.Hostname != "test-host" {
		t.Fatalf("result = %+v", got)
	}
	if len(agent.requests) != 1 || !agent.requests[0].DryRun {
		t.Fatalf("requests = %+v", agent.requests)
	}
}

func TestSSHHardenApplyRequiresMatchingHostname(t *testing.T) {
	body := `{"port":2222,"disable_root":true,"disable_password":true,"admin_user":"deploy","confirm":"test-host"}`
	agent := &fakeSSHAgent{fn: func(req protocol.SSHHardenRequest) (protocol.SSHHardenResult, error) {
		return protocol.SSHHardenResult{
			Available: true, DryRun: req.DryRun, Hostname: "test-host",
			TargetPorts: []int{2222, 22}, EscapePorts: []int{22}, Changed: true,
		}, nil
	}}
	m := testModule(t)
	m.SetAgent(agent)
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, postAdmin("/ssh/harden", body))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(agent.requests) != 2 || !agent.requests[0].DryRun || agent.requests[1].DryRun {
		t.Fatalf("requests = %+v", agent.requests)
	}

	bad := `{"port":2222,"disable_password":true,"admin_user":"deploy","confirm":"wrong-host"}`
	agent.requests = nil
	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, postAdmin("/ssh/harden", bad))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), CodeConfirmInvalid) {
		t.Fatalf("bad confirm status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(agent.requests) != 1 {
		t.Fatalf("wrong confirm reached apply: %+v", agent.requests)
	}
}

func TestSSHHardenMissingAgentIs503(t *testing.T) {
	m := testModule(t)
	body := `{"port":2222,"disable_password":true,"admin_user":"deploy"}`
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, postAdmin("/ssh/harden?dry_run=1", body))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), CodeAgentUnavailable) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestSSHHardenRejectsUnknownFieldsAndBadDryRun(t *testing.T) {
	m := testModule(t)
	agent := &fakeSSHAgent{}
	m.SetAgent(agent)
	body := `{"port":2222,"disable_password":true,"admin_user":"deploy","shell":"sh"}`
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, postAdmin("/ssh/harden?dry_run=1", body))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), CodeRequestInvalid) {
		t.Fatalf("unknown field status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, postAdmin("/ssh/harden?dry_run=maybe",
		`{"port":2222,"disable_password":true,"admin_user":"deploy"}`))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), CodeRequestInvalid) {
		t.Fatalf("bad dry_run status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(agent.requests) != 0 {
		t.Fatalf("invalid requests reached agent: %+v", agent.requests)
	}
}

func TestSSHHardenStatusMapping(t *testing.T) {
	cases := map[string]int{
		protocol.CodeSSHUnavailable:            http.StatusServiceUnavailable,
		protocol.CodeSSHSshdMissing:            http.StatusServiceUnavailable,
		protocol.CodeSSHBusy:                   http.StatusConflict,
		protocol.CodeSSHPublicKeyMissing:       http.StatusUnprocessableEntity,
		protocol.CodeSSHIncludePortUnsupported: http.StatusUnprocessableEntity,
		protocol.CodeSSHValidateFailed:         http.StatusUnprocessableEntity,
		protocol.CodeSSHReloadFailed:           http.StatusBadGateway,
		protocol.CodeSSHRollbackFailed:         http.StatusInternalServerError,
	}
	for code, want := range cases {
		if got := sshHardenStatus(code); got != want {
			t.Fatalf("%s = %d, want %d", code, got, want)
		}
	}
}

type captureAudit struct{ events []audit.Event }

func (c *captureAudit) Emit(_ context.Context, ev audit.Event) { c.events = append(c.events, ev) }

func TestSSHAuditHasNoKeyPathOrContent(t *testing.T) {
	sink := &captureAudit{}
	audit.SetSink(sink)
	defer audit.SetSink(nil)
	res := protocol.SSHHardenResult{
		Hostname: "test-host", TargetPorts: []int{2222, 22}, EscapePorts: []int{22},
		BackupDir:   "/host/backups/ssh-1",
		BackupFiles: []string{"/host/backups/ssh-1/000-sshd_config"},
	}
	emitSSHAudit(context.Background(), false, "admin", SSHHardenInput{
		Port: 2222, DisablePassword: true, AdminUser: "deploy",
	}, res, nil)
	if len(sink.events) != 1 {
		t.Fatalf("events = %+v", sink.events)
	}
	ev := sink.events[0]
	if ev.Actor != "admin" || ev.Extra["hostname"] != "test-host" || ev.Extra["backup_name"] != "ssh-1" {
		t.Fatalf("event = %+v", ev)
	}
	if ev.Path != "" {
		t.Fatalf("audit path leaked: %q", ev.Path)
	}
	text := strings.ToLower(strings.TrimSpace(strings.Join([]string{
		ev.Actor, ev.Event, ev.Module, ev.Tool, ev.Path, ev.SHA256,
	}, " ")))
	for _, forbidden := range []string{"authorized_keys", "private", "cipher"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("audit contains %q: %+v", forbidden, ev)
		}
	}
}
