package agentcore

// P4a-7c approval tests: both compose tool ids are real tokens in the fixture
// gate, not a DisableApproval shortcut.

import (
	"net/http"
	"testing"

	"saopanel/pkg/approvaltoken"
	"saopanel/pkg/protocol"
)

func TestAPIComposeApprovalRisk(t *testing.T) {
	if got := toolRisk(apiToolDockerCompose); got != apiApprovalRiskWrite {
		t.Fatalf("docker.compose risk = %q, want write", got)
	}
	if got := toolRisk(apiToolDockerComposeDown); got != apiApprovalRiskDestructive {
		t.Fatalf("docker.compose.down risk = %q, want destructive", got)
	}
	if got := toolRisk(apiToolDockerComposeRemove); got != apiApprovalRiskDestructive {
		t.Fatalf("docker.compose.remove risk = %q, want destructive", got)
	}
}

// TestAPIComposeWriteApproval covers save and apply: save is a PUT with the
// file body, apply is a POST with no body, and both are one tool. The third
// docker.compose route, up, has its own test below.
func TestAPIComposeWriteApproval(t *testing.T) {
	fx := newApprovalFixture(t)
	mgr := &apiDockerManager{data: protocol.DockerComposeSaveResult{
		Project: "shop", Path: "/root/compose/shop/compose.yaml", Services: []string{"web"},
	}}
	fx.s.docker = mgr

	save := apiPathCompose + "/shop"
	saveBody := jsonBytes(t, map[string]string{"yaml": "services:\n  web:\n    image: nginx\n"})
	saveToken := fx.mint(t, apiToolDockerCompose, http.MethodPut, save, saveBody, nil)
	if rec := fx.do(t, http.MethodPut, save, saveBody, saveToken); rec.Code != http.StatusOK {
		t.Fatalf("approved save: status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.Action != protocol.DockerActionComposeSave ||
		call.Project != "shop" || call.YAML == "" {
		t.Fatalf("approved save request = %+v", call)
	}

	mgr.calls = nil
	apply := apiPathCompose + "/shop/apply"
	applyToken := fx.mint(t, apiToolDockerCompose, http.MethodPost, apply, nil, nil)
	if rec := fx.do(t, http.MethodPost, apply, nil, applyToken); rec.Code != http.StatusOK {
		t.Fatalf("approved apply: status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.Action != protocol.DockerActionComposeApply {
		t.Fatalf("approved apply request = %+v", call)
	}

	// An unapproved save never reaches the manager.
	mgr.calls = nil
	wantAPIError(t, fx.do(t, http.MethodPut, save, saveBody, ""),
		http.StatusForbidden, codeApprovalRequired)
	if n := fx.consumedCount(t); n != 2 {
		t.Fatalf("consumed rows = %d, want the save and the apply only", n)
	}
}

// TestAPIComposeUpApproval covers the write-class member start: docker.compose,
// the query confirm dockerctl also requires, and the one-shot token.
func TestAPIComposeUpApproval(t *testing.T) {
	fx := newApprovalFixture(t)
	mgr := &apiDockerManager{data: protocol.DockerComposeResult{
		Project: "shop", Action: protocol.DockerActionComposeUp, Started: []string{"web"},
	}}
	fx.s.docker = mgr

	up := apiPathCompose + "/shop/up?confirm=shop"
	upToken := fx.mint(t, apiToolDockerCompose, http.MethodPost, up, nil, nil)
	if rec := fx.do(t, http.MethodPost, up, nil, upToken); rec.Code != http.StatusOK {
		t.Fatalf("approved up: status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.Action != protocol.DockerActionComposeUp ||
		call.Project != "shop" || call.Confirm != "shop" {
		t.Fatalf("approved up request = %+v", call)
	}

	// The route is write-class: a destructive token is refused before consume.
	mgr.calls = nil
	destructive := func(c *approvaltoken.Claims) { c.Risk = apiApprovalRiskDestructive }
	badRisk := fx.mint(t, apiToolDockerCompose, http.MethodPost, up, nil, destructive)
	wantAPIError(t, fx.do(t, http.MethodPost, up, nil, badRisk),
		http.StatusForbidden, codeApprovalRiskMismatch)

	if n := fx.consumedCount(t); n != 1 {
		t.Fatalf("consumed rows = %d, want the approved up only", n)
	}
	if len(mgr.calls) != 0 {
		t.Fatalf("a refused up reached the manager: %+v", mgr.calls)
	}
}

// TestAPIComposeDownApproval covers the destructive member stop: the risk class,
// the tool binding, the query confirm (§4.7) and the one-shot token.
func TestAPIComposeDownApproval(t *testing.T) {
	fx := newApprovalFixture(t)
	mgr := &apiDockerManager{data: protocol.DockerComposeResult{
		Project: "shop", Action: protocol.DockerActionComposeDown, Stopped: []string{"web"},
	}}
	fx.s.docker = mgr

	down := apiPathCompose + "/shop/down?confirm=shop"
	destructive := func(c *approvaltoken.Claims) { c.Risk = apiApprovalRiskDestructive }
	downToken := fx.mint(t, apiToolDockerComposeDown, http.MethodPost, down, nil, destructive)
	if rec := fx.do(t, http.MethodPost, down, nil, downToken); rec.Code != http.StatusOK {
		t.Fatalf("approved down: status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.Action != protocol.DockerActionComposeDown ||
		call.Project != "shop" || call.Confirm != "shop" || call.RemoveVolumes {
		t.Fatalf("approved down request = %+v", call)
	}

	// The same one-shot token cannot be replayed.
	if rec := fx.do(t, http.MethodPost, down, nil, downToken); rec.Code != http.StatusConflict {
		t.Fatalf("replayed down: status = %d (%s)", rec.Code, rec.Body)
	}

	// A write-class token cannot authorize the destructive route, and a token
	// minted for another tool cannot either.
	mgr.calls = nil
	writeRisk := fx.mint(t, apiToolDockerComposeDown, http.MethodPost, down, nil, nil)
	wantAPIError(t, fx.do(t, http.MethodPost, down, nil, writeRisk),
		http.StatusForbidden, codeApprovalRiskMismatch)
	otherTool := fx.mint(t, apiToolDockerCompose, http.MethodPost, down, nil, destructive)
	wantAPIError(t, fx.do(t, http.MethodPost, down, nil, otherTool),
		http.StatusForbidden, codeApprovalToolMismatch)

	// A wrong or missing confirm is 422 and keeps the token: §4.7 checks it
	// before consume, so the client can retry with the right project name.
	for _, bad := range []string{
		apiPathCompose + "/shop/down?confirm=other",
		apiPathCompose + "/shop/down",
	} {
		token := fx.mint(t, apiToolDockerComposeDown, http.MethodPost, bad, nil, destructive)
		wantAPIError(t, fx.do(t, http.MethodPost, bad, nil, token),
			http.StatusUnprocessableEntity, codeArgsInvalid)
	}

	if n := fx.consumedCount(t); n != 1 {
		t.Fatalf("consumed rows = %d, want the approved down only", n)
	}
	if len(mgr.calls) != 0 {
		t.Fatalf("a refused down reached the manager: %+v", mgr.calls)
	}
}

// TestAPIComposeRemoveApproval covers the project removal: destructive, the
// DELETE token binds method + query, the query confirm (§4.7) is checked before
// consume, and remove_volumes is part of the hashed request.
func TestAPIComposeRemoveApproval(t *testing.T) {
	fx := newApprovalFixture(t)
	mgr := &apiDockerManager{data: protocol.DockerComposeRemoveResult{
		Project: "shop", Removed: true, RemovedVolumes: true,
	}}
	fx.s.docker = mgr

	remove := apiPathCompose + "/shop?confirm=shop&remove_volumes=1"
	destructive := func(c *approvaltoken.Claims) { c.Risk = apiApprovalRiskDestructive }
	removeToken := fx.mint(t, apiToolDockerComposeRemove, http.MethodDelete, remove, nil, destructive)
	if rec := fx.do(t, http.MethodDelete, remove, nil, removeToken); rec.Code != http.StatusOK {
		t.Fatalf("approved remove: status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.Action != protocol.DockerActionComposeRemove ||
		call.Project != "shop" || call.Confirm != "shop" || !call.RemoveVolumes {
		t.Fatalf("approved remove request = %+v", call)
	}

	// The one-shot token cannot be replayed.
	if rec := fx.do(t, http.MethodDelete, remove, nil, removeToken); rec.Code != http.StatusConflict {
		t.Fatalf("replayed remove: status = %d (%s)", rec.Code, rec.Body)
	}

	// A write-class token, the member stop's token and a token minted for the
	// same path without the volume switch are all refused before consume.
	mgr.calls = nil
	writeRisk := fx.mint(t, apiToolDockerComposeRemove, http.MethodDelete, remove, nil, nil)
	wantAPIError(t, fx.do(t, http.MethodDelete, remove, nil, writeRisk),
		http.StatusForbidden, codeApprovalRiskMismatch)
	downTool := fx.mint(t, apiToolDockerComposeDown, http.MethodDelete, remove, nil, destructive)
	wantAPIError(t, fx.do(t, http.MethodDelete, remove, nil, downTool),
		http.StatusForbidden, codeApprovalToolMismatch)
	// remove_volumes is part of the hashed args, not an advisory flag.
	noVolumes := apiPathCompose + "/shop?confirm=shop"
	argsMismatch := fx.mint(t, apiToolDockerComposeRemove, http.MethodDelete, noVolumes, nil, destructive)
	wantAPIError(t, fx.do(t, http.MethodDelete, remove, nil, argsMismatch),
		http.StatusForbidden, codeApprovalArgsMismatch)

	// A wrong or missing confirm is 422 and keeps the token: §4.7 runs before
	// consume, so the client can retry with the right project name.
	for _, bad := range []string{
		apiPathCompose + "/shop?confirm=other",
		apiPathCompose + "/shop",
	} {
		token := fx.mint(t, apiToolDockerComposeRemove, http.MethodDelete, bad, nil, destructive)
		wantAPIError(t, fx.do(t, http.MethodDelete, bad, nil, token),
			http.StatusUnprocessableEntity, codeArgsInvalid)
	}

	if n := fx.consumedCount(t); n != 1 {
		t.Fatalf("consumed rows = %d, want the approved remove only", n)
	}
	if len(mgr.calls) != 0 {
		t.Fatalf("a refused remove reached the manager: %+v", mgr.calls)
	}
}
