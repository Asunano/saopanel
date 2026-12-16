package agentcore

import (
	"net/http"
	"testing"

	"saopanel/pkg/approvaltoken"
	"saopanel/pkg/protocol"
)

func TestAPIDockerHostMirrorRoute(t *testing.T) {
	if writeToolMethod[apiToolDockerHostMirror] != http.MethodPut {
		t.Fatalf("mirror method = %q", writeToolMethod[apiToolDockerHostMirror])
	}
	fx := newApprovalFixture(t)
	mgr := &apiDockerManager{data: protocol.DockerMirrorResult{
		DaemonConfig: "/etc/docker/daemon.json", Restarted: true, Verified: true,
	}}
	fx.s.docker = mgr
	body := jsonBytes(t, map[string]any{
		"registry_mirrors":    []string{"https://mirror.example"},
		"insecure_registries": []string{"reg:5000"},
		"https_proxy":         "http://proxy:8443",
	})
	token := fx.mint(t, apiToolDockerHostMirror, http.MethodPut, apiPathDockerHostMirror, body, nil)
	rec := fx.do(t, http.MethodPut, apiPathDockerHostMirror, body, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	call := dockerCall(t, mgr)
	if call.Action != protocol.DockerActionHostMirror ||
		call.RegistryMirrors[0] != "https://mirror.example" ||
		call.InsecureRegistries[0] != "reg:5000" || call.HTTPSProxy != "http://proxy:8443" {
		t.Fatalf("call = %+v", call)
	}
	if out := dataAs[protocol.DockerMirrorResult](t, envelopeOf(t, rec)); !out.Verified {
		t.Fatalf("payload = %+v", out)
	}
}

func TestAPIDockerHostMirrorNeedsApproval(t *testing.T) {
	fx := newApprovalFixture(t)
	fx.s.docker = &apiDockerManager{}
	body := []byte(`{"registry_mirrors":["https://m.example"]}`)
	wantAPIError(t, fx.do(t, http.MethodPut, apiPathDockerHostMirror, body, ""),
		http.StatusForbidden, codeApprovalRequired)
}

func TestAPIDockerHostMirrorValidation(t *testing.T) {
	mgr := &apiDockerManager{}
	s := newDockerHTTPTestServer(t, mgr)
	wantAPIError(t, apiWriteBody(t, s, http.MethodPut, apiPathDockerHostMirror, apiTestToken,
		[]byte(`{"unknown":1}`), nil), http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	wantAPIError(t, apiWriteBody(t, s, http.MethodPost, apiPathDockerHostMirror, apiTestToken,
		[]byte(`{}`), nil), http.StatusMethodNotAllowed, "method_not_allowed")
	if len(mgr.calls) != 0 {
		t.Fatalf("invalid body reached backend: %+v", mgr.calls)
	}
}

func TestAPIDockerHostUninstallRoute(t *testing.T) {
	if writeToolMethod[apiToolDockerHostUninstall] != http.MethodPost {
		t.Fatalf("uninstall method = %q", writeToolMethod[apiToolDockerHostUninstall])
	}
	if toolRisk(apiToolDockerHostUninstall) != apiApprovalRiskDestructive ||
		toolRisk(apiToolDockerHostMirror) != apiApprovalRiskWrite {
		t.Fatalf("risks = %q/%q", toolRisk(apiToolDockerHostUninstall), toolRisk(apiToolDockerHostMirror))
	}
	fx := newApprovalFixture(t)
	mgr := &apiDockerManager{data: protocol.DockerUninstallResult{
		KeepData: true, Packages: []string{"docker.io"},
	}}
	fx.s.docker = mgr
	body := jsonBytes(t, map[string]any{"confirm": dockerUninstallConfirm, "keep_data": true})
	token := fx.mint(t, apiToolDockerHostUninstall, http.MethodPost, apiPathDockerHostUninstall, body,
		func(c *approvaltoken.Claims) { c.Risk = apiApprovalRiskDestructive })
	rec := fx.do(t, http.MethodPost, apiPathDockerHostUninstall, body, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	call := dockerCall(t, mgr)
	if call.Action != protocol.DockerActionHostUninstall || call.Confirm != dockerUninstallConfirm ||
		call.KeepData == nil || !*call.KeepData {
		t.Fatalf("call = %+v", call)
	}
	if out := dataAs[protocol.DockerUninstallResult](t, envelopeOf(t, rec)); !out.KeepData {
		t.Fatalf("payload = %+v", out)
	}
}

// The destructive gate repeats the phrase before the token is consumed, so a
// mistyped confirmation leaves the token usable.
func TestAPIDockerHostUninstallConfirm(t *testing.T) {
	fx := newApprovalFixture(t)
	mgr := &apiDockerManager{data: protocol.DockerUninstallResult{}}
	fx.s.docker = mgr
	for _, body := range []string{
		`{}`,
		`{"confirm":"uninstall docker","keep_data":true}`,
		`{"confirm":"安装 Docker","keep_data":true}`,
	} {
		token := fx.mint(t, apiToolDockerHostUninstall, http.MethodPost, apiPathDockerHostUninstall,
			[]byte(body), func(c *approvaltoken.Claims) { c.Risk = apiApprovalRiskDestructive })
		wantAPIError(t, fx.do(t, http.MethodPost, apiPathDockerHostUninstall, []byte(body), token),
			http.StatusUnprocessableEntity, "args_invalid")
	}
	if len(mgr.calls) != 0 {
		t.Fatalf("confirm failures reached backend: %+v", mgr.calls)
	}
	if n := fx.consumedCount(t); n != 0 {
		t.Fatalf("confirm failures consumed %d token(s)", n)
	}
	// A write-class token is not accepted for a destructive route.
	body := []byte(`{"confirm":"UNINSTALL DOCKER","keep_data":true}`)
	writeToken := fx.mint(t, apiToolDockerHostUninstall, http.MethodPost, apiPathDockerHostUninstall, body, nil)
	wantAPIError(t, fx.do(t, http.MethodPost, apiPathDockerHostUninstall, body, writeToken),
		http.StatusForbidden, codeApprovalRiskMismatch)
}

func TestAPIDockerHostUninstallMethod(t *testing.T) {
	s := newDockerHTTPTestServer(t, &apiDockerManager{})
	rec := apiDo(t, s, http.MethodPut, apiPathDockerHostUninstall, apiTestToken, "")
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("status = %d, allow = %q", rec.Code, rec.Header().Get("Allow"))
	}
}

// The settings page sends arrays, but a script may send one separated string;
// both must reach the backend as the same canonical array.
func TestAPIDockerHostMirrorAcceptsStringList(t *testing.T) {
	mgr := &apiDockerManager{}
	s := newDockerHTTPTestServer(t, mgr)
	body := []byte(`{"registry_mirrors":"https://a.example, https://b.example\nhttps://c.example"}`)
	rec := apiWriteBody(t, s, http.MethodPut, apiPathDockerHostMirror, apiTestToken, body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	call := dockerCall(t, mgr)
	if len(call.RegistryMirrors) != 3 || call.RegistryMirrors[2] != "https://c.example" {
		t.Fatalf("mirrors = %v", call.RegistryMirrors)
	}
}
