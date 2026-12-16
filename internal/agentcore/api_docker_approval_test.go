package agentcore

// P4a-7 approval and error tests: the two Docker tools are real tokens in the
// fixture gate, not a DisableApproval shortcut.

import (
	"errors"
	"net/http"
	"testing"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/approvaltoken"
	"saopanel/pkg/protocol"
)

func TestAPIDockerErrorMapping(t *testing.T) {
	cases := []struct {
		code   string
		status int
	}{
		{protocol.CodeDockerRequestInvalid, http.StatusUnprocessableEntity},
		{protocol.CodeDockerContainerInvalid, http.StatusUnprocessableEntity},
		{protocol.CodeDockerImageInvalid, http.StatusUnprocessableEntity},
		{protocol.CodeDockerComposeInvalid, http.StatusUnprocessableEntity},
		{protocol.CodeDockerConfirmInvalid, http.StatusUnprocessableEntity},
		{protocol.CodeDockerUnsupported, http.StatusUnprocessableEntity},
		{protocol.CodeDockerContainerNotFound, http.StatusNotFound},
		{protocol.CodeDockerImageNotFound, http.StatusNotFound},
		{protocol.CodeDockerComposeNotFound, http.StatusNotFound},
		{protocol.CodeDockerNetworkNotFound, http.StatusNotFound},
		{protocol.CodeDockerConflict, http.StatusConflict},
		{protocol.CodeDockerDisabled, http.StatusServiceUnavailable},
		{protocol.CodeDockerUnavailable, http.StatusServiceUnavailable},
		{protocol.CodeDockerAdminRequired, http.StatusServiceUnavailable},
		{protocol.CodeDockerNotAllowed, http.StatusServiceUnavailable},
		{protocol.CodeDockerRootRequired, http.StatusServiceUnavailable},
		{protocol.CodeDockerNodeOffline, http.StatusServiceUnavailable},
		{protocol.CodeDockerTimeout, http.StatusGatewayTimeout},
		{protocol.CodeDockerError, http.StatusBadGateway},
	}
	for _, tc := range cases {
		if got := dockerHTTPStatus(tc.code); got != tc.status {
			t.Fatalf("dockerHTTPStatus(%q) = %d, want %d", tc.code, got, tc.status)
		}
	}
	if got := dockerHTTPStatus("something_else"); got != http.StatusBadGateway {
		t.Fatalf("unknown code status = %d, want 502", got)
	}

	mgr := &apiDockerManager{err: dockerctl.Coded(protocol.CodeDockerTimeout, "Docker 操作超时")}
	s := newDockerHTTPTestServer(t, mgr)
	wantAPIError(t, apiGet(t, s, apiPathDockerStatus, nil),
		http.StatusGatewayTimeout, protocol.CodeDockerTimeout)

	mgr.err = errors.New("boom")
	wantAPIError(t, apiGet(t, s, apiPathDockerStatus, nil),
		http.StatusBadGateway, protocol.CodeDockerError)
}

func TestAPIDockerApprovalRisk(t *testing.T) {
	if toolRisk(apiToolDockerContainer) != apiApprovalRiskWrite {
		t.Fatal("docker.container must be write")
	}
	if toolRisk(apiToolDockerContainerRemove) != apiApprovalRiskDestructive {
		t.Fatal("docker.container.remove must be destructive")
	}
	if writeToolMethod[apiToolDockerContainer] != http.MethodPost ||
		writeToolMethod[apiToolDockerContainerRemove] != http.MethodDelete {
		t.Fatalf("docker write methods = %q/%q",
			writeToolMethod[apiToolDockerContainer], writeToolMethod[apiToolDockerContainerRemove])
	}

	fx := newApprovalFixture(t)
	mgr := &apiDockerManager{data: protocol.DockerContainerAction{
		ID: "web", Name: "web", Action: protocol.DockerActionStart,
	}}
	fx.s.docker = mgr
	start := apiPathContainers + "/web/start"
	token := fx.mint(t, apiToolDockerContainer, http.MethodPost, start, nil, nil)
	if rec := fx.do(t, http.MethodPost, start, nil, token); rec.Code != http.StatusOK {
		t.Fatalf("approved start: status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.Action != protocol.DockerActionStart {
		t.Fatalf("approved start request = %+v", call)
	}

	destructive := func(c *approvaltoken.Claims) { c.Risk = apiApprovalRiskDestructive }
	wrongRisk := fx.mint(t, apiToolDockerContainer, http.MethodPost, start, nil, destructive)
	wantAPIError(t, fx.do(t, http.MethodPost, start, nil, wrongRisk),
		http.StatusForbidden, codeApprovalRiskMismatch)

	mgr.calls = nil
	mgr.data = protocol.DockerRemoveResult{ID: "web", Name: "web", Removed: true}
	remove := apiPathContainers + "/web?confirm=web"
	removeToken := fx.mint(t, apiToolDockerContainerRemove, http.MethodDelete, remove, nil, destructive)
	if rec := fx.do(t, http.MethodDelete, remove, nil, removeToken); rec.Code != http.StatusOK {
		t.Fatalf("approved remove: status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.Confirm != "web" || call.Action != protocol.DockerActionRemove {
		t.Fatalf("approved remove request = %+v", call)
	}

	writeToken := fx.mint(t, apiToolDockerContainerRemove, http.MethodDelete, remove, nil, nil)
	wantAPIError(t, fx.do(t, http.MethodDelete, remove, nil, writeToken),
		http.StatusForbidden, codeApprovalRiskMismatch)

	// Missing confirm is a malformed request, not a spent approval.
	noConfirm := apiPathContainers + "/web"
	noConfirmToken := fx.mint(t, apiToolDockerContainerRemove, http.MethodDelete,
		noConfirm, nil, destructive)
	wantAPIError(t, fx.do(t, http.MethodDelete, noConfirm, nil, noConfirmToken),
		http.StatusUnprocessableEntity, codeArgsInvalid)
	if n := fx.consumedCount(t); n != 2 {
		t.Fatalf("consumed rows = %d, want the start and the remove only", n)
	}
}

func TestAPIDockerCapabilityDomain(t *testing.T) {
	if agentapi.DomainDocker != "docker" {
		t.Fatalf("DomainDocker = %q", agentapi.DomainDocker)
	}
	dom := dockerDomainCapability()
	want := []string{"status", "containers", "inspect", "logs", "logs.follow", "stats",
		"start", "stop", "restart", "rename", "remove",
		"images", "image.remove", "image.prune", "image.pull",
		"networks", "network.create", "network.remove",
		"volumes", "volume.create", "volume.remove",
		"compose", "compose.file", "compose.save", "compose.apply", "compose.down",
		"compose.logs"}
	if !dom.Read || !dom.Write || dom.LongTasks || dom.Approval != agentapi.ApprovalRequiredForWrite {
		t.Fatalf("docker domain = %+v", dom)
	}
	if len(dom.Features) != len(want) {
		t.Fatalf("features = %v, want %v", dom.Features, want)
	}
	for i := range want {
		if dom.Features[i] != want[i] {
			t.Fatalf("features = %v, want %v", dom.Features, want)
		}
	}
	if dom.Streaming == nil || len(dom.Streaming) != 1 || dom.Streaming[0] != "sse" {
		t.Fatalf("streaming = %v, want [sse]", dom.Streaming)
	}
}
