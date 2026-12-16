package agentcore

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func cmdDiagCall(t *testing.T, s *APIServer, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw := jsonBytes(t, body)
	return apiWriteBody(t, s, http.MethodPost, apiPathCmdDiag, apiTestToken, raw, nil)
}

func cmdRunCall(t *testing.T, s *APIServer, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw := jsonBytes(t, body)
	return apiWriteBody(t, s, http.MethodPost, apiPathCmdRun, apiTestToken, raw, nil)
}

func TestAPICmdDiagUptime(t *testing.T) {
	if _, ok := findFixedBinary("/usr/bin/uptime", "/bin/uptime"); !ok {
		t.Skip("uptime binary is not installed")
	}
	s, _ := newTestAPIServer(t, APIOptions{})
	rec := cmdDiagCall(t, s, map[string]any{"command": "uptime"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	res := dataAs[CmdDiagResult](t, envelopeOf(t, rec))
	if res.Command != "uptime" || !res.OK || res.ExitCode != 0 || res.Stdout == "" {
		t.Fatalf("uptime result = %+v", res)
	}
	if res.ElapsedMS < 0 {
		t.Fatalf("elapsed_ms = %d", res.ElapsedMS)
	}
}

func TestAPICmdDiagPSTop(t *testing.T) {
	if _, ok := findFixedBinary("/usr/bin/ps", "/bin/ps"); !ok {
		t.Skip("ps binary is not installed")
	}
	s, _ := newTestAPIServer(t, APIOptions{})
	rec := cmdDiagCall(t, s, map[string]any{"command": "ps_top", "top": 3})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	res := dataAs[CmdDiagResult](t, envelopeOf(t, rec))
	if res.Command != "ps_top" || res.ExitCode != 0 || !res.OK {
		t.Fatalf("ps_top result = %+v", res)
	}
	trimmed := strings.TrimRight(res.Stdout, "\n")
	if trimmed != "" && strings.Count(trimmed, "\n")+1 > 3 {
		t.Fatalf("ps_top returned more than 3 lines: %q", res.Stdout)
	}
	if !res.Truncated {
		t.Fatalf("ps_top with top=3 should set truncated: %+v", res)
	}
}

func invalidCmdDiagBodies() []map[string]any {
	return []map[string]any{
		{"command": "nope"},
		{"command": "systemctl_status"},
		{"command": "systemctl_status", "unit": "bad unit"},
		{"command": "systemctl_status", "unit": "--now"},
		{"command": "systemctl_status", "unit": strings.Repeat("a", cmdDiagUnitMax+1)},
		{"command": "journalctl_unit"},
		{"command": "journalctl_unit", "unit": "ssh.service", "lines": 0},
		{"command": "journalctl_unit", "unit": "ssh.service", "lines": 501},
		{"command": "journalctl_unit", "unit": "ssh.service;rm", "lines": 10},
		{"command": "ps_top", "top": 0},
		{"command": "ps_top", "top": 51},
		{"command": "df", "mount": "relative/path"},
		{"command": "df", "mount": "/tmp/../etc"},
		{"command": "df", "mount": "/tmp/with space"},
		{"command": "df", "mount": "/tmp/\x00x"},
		{"command": "uptime", "flag": "-a"},
		{"command": "uname", "lines": 10, "top": 10, "mount": "/x"},
		{"command": ""},
	}
}

func TestAPICmdDiagValidation(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	for _, body := range invalidCmdDiagBodies() {
		rec := cmdDiagCall(t, s, body)
		wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
	}
}

func TestAPICmdDiagMethodsAndUnknownPaths(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	rec := apiDo(t, s, http.MethodGet, apiPathCmdDiag, apiTestToken, "")
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("GET diag = %d Allow %q (%s)", rec.Code, rec.Header().Get("Allow"), rec.Body)
	}
	rec = apiDo(t, s, http.MethodGet, "/v1/cmd/unknown", apiTestToken, "")
	wantAPIError(t, rec, http.StatusNotFound, "not_found")
}

func tooManyArgs() []string {
	args := make([]string, cmdRunMaxArgs+1)
	for i := range args {
		args[i] = "a"
	}
	return args
}

func invalidCmdRunBodies() []map[string]any {
	return []map[string]any{
		{"command": "echo"},
		{"command": ""},
		{"command": "/bin/echo\x00"},
		{"command": "/bin/../bin/echo"},
		{"command": "/" + strings.Repeat("a", cmdRunMaxCommandBytes)},
		{"command": "/bin/echo", "args": tooManyArgs()},
		{"command": "/bin/echo", "args": []string{strings.Repeat("a", cmdRunMaxArgBytes+1)}},
		{"command": "/bin/echo", "args": []string{"a\x00b"}},
		{"command": "/bin/echo", "args": []string{"ok"}, "shell": true},
	}
}

func TestAPICmdRunValidation(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	for _, body := range invalidCmdRunBodies() {
		rec := cmdRunCall(t, s, body)
		wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
	}
}

func TestAPICmdRunEcho(t *testing.T) {
	if _, ok := findFixedBinary("/bin/echo", "/usr/bin/echo"); !ok {
		t.Skip("echo binary is not installed")
	}
	s, _ := newTestAPIServer(t, APIOptions{})
	rec := cmdRunCall(t, s, map[string]any{"command": "/bin/echo", "args": []string{"hello"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	res := dataAs[CmdRunResult](t, envelopeOf(t, rec))
	if res.Command != "/bin/echo" || !res.OK || res.ExitCode != 0 {
		t.Fatalf("echo result = %+v", res)
	}
	if res.Stdout != "hello\n" || len(res.Args) != 1 || res.Args[0] != "hello" {
		t.Fatalf("echo output/args = %+v", res)
	}
}

func TestAPICmdRunCanceledContext(t *testing.T) {
	if _, ok := findFixedBinary("/bin/sleep", "/usr/bin/sleep"); !ok {
		t.Skip("sleep binary is not installed")
	}
	s, _ := newTestAPIServer(t, APIOptions{})
	req := httptest.NewRequest(http.MethodPost, apiPathCmdRun,
		strings.NewReader(`{"command":"/bin/sleep","args":["1"]}`))
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	ctx, cancel := context.WithCancel(req.Context())
	cancel()
	req = req.WithContext(ctx)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("canceled status = %d (%s)", rec.Code, rec.Body)
	}
	res := dataAs[CmdRunResult](t, envelopeOf(t, rec))
	if res.OK || res.Error == "" {
		t.Fatalf("canceled result = %+v", res)
	}
}

func TestAPICmdRunRequiresApproval(t *testing.T) {
	fx := newApprovalFixture(t)
	body := jsonBytes(t, map[string]any{"command": "/bin/echo", "args": []string{"approved"}})
	rec := fx.do(t, http.MethodPost, apiPathCmdRun, body, "")
	wantAPIError(t, rec, http.StatusForbidden, codeApprovalRequired)
	wrongBody := jsonBytes(t, map[string]any{"command": "/bin/echo", "args": []string{"other"}})
	wrongToken := fx.mint(t, apiToolCmdRun, http.MethodPost, apiPathCmdRun, wrongBody, nil)
	rec = fx.do(t, http.MethodPost, apiPathCmdRun, body, wrongToken)
	wantAPIError(t, rec, http.StatusForbidden, codeApprovalArgsMismatch)
	token := fx.mint(t, apiToolCmdRun, http.MethodPost, apiPathCmdRun, body, nil)
	rec = fx.do(t, http.MethodPost, apiPathCmdRun, body, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("approved status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	res := dataAs[CmdRunResult](t, envelopeOf(t, rec))
	if !res.OK || res.Stdout != "approved\n" || res.ExitCode != 0 {
		t.Fatalf("approved result = %+v", res)
	}
	rec = fx.do(t, http.MethodPost, apiPathCmdRun, body, token)
	wantAPIError(t, rec, http.StatusConflict, codeApprovalReplayed)
}
