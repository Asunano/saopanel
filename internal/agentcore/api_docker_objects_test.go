package agentcore

// P4a-7d route tests: the fake dockerManager proves what the HTTP layer passes
// on, while the handler's own code decides validation and response shape. Real
// approval tokens are exercised at the end.

import (
	"context"
	"net/http"
	"testing"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/approvaltoken"
	"saopanel/pkg/protocol"
)

// dockerStorageManager repeats the backend's confirm checks so a mistyped or
// missing confirmation fails like dockerctl even when the gate is disabled.
type dockerStorageManager struct {
	calls []protocol.DockerManageRequest
	data  any
	err   error
}

func (f *dockerStorageManager) Do(_ context.Context, req protocol.DockerManageRequest) (any, error) {
	f.calls = append(f.calls, req)
	if f.err != nil {
		return nil, f.err
	}
	switch req.Action {
	case protocol.DockerActionNetworkRemove:
		if req.Confirm != "bridge" {
			return nil, dockerctl.Coded(protocol.CodeDockerConfirmInvalid, "请准确输入网络名称确认删除")
		}
	case protocol.DockerActionVolumeRemove:
		if req.Confirm != req.ID {
			return nil, dockerctl.Coded(protocol.CodeDockerConfirmInvalid, "请准确输入存储卷名称确认删除")
		}
	}
	return f.data, nil
}

func storageCall(t *testing.T, mgr *dockerStorageManager) protocol.DockerManageRequest {
	t.Helper()
	if len(mgr.calls) != 1 {
		t.Fatalf("manager calls = %d, want 1", len(mgr.calls))
	}
	return mgr.calls[0]
}

func TestAPIDockerStorageCreate(t *testing.T) {
	mgr := &dockerStorageManager{data: protocol.DockerNetworkCreateResult{
		ID: "n1", Name: "edge", Driver: "bridge",
	}}
	s := newDockerObjectServer(t, mgr)
	rec := apiWriteBody(t, s, http.MethodPost, apiPathNetworks, apiTestToken,
		[]byte(`{"name":"edge","driver":"bridge"}`), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("network create status = %d (%s)", rec.Code, rec.Body)
	}
	if call := storageCall(t, mgr); call.Action != protocol.DockerActionNetworkCreate ||
		call.Name != "edge" || call.Driver != "bridge" {
		t.Fatalf("network create request = %+v", call)
	}
	if out := dataAs[protocol.DockerNetworkCreateResult](t, envelopeOf(t, rec)); out.Name != "edge" {
		t.Fatalf("network create payload = %+v", out)
	}

	mgr.calls = nil
	mgr.data = protocol.DockerVolume{Name: "data", Driver: "local"}
	rec = apiWriteBody(t, s, http.MethodPost, apiPathVolumes, apiTestToken,
		[]byte(`{"name":"data","driver":"local"}`), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("volume create status = %d (%s)", rec.Code, rec.Body)
	}
	if call := storageCall(t, mgr); call.Action != protocol.DockerActionVolumeCreate ||
		call.Name != "data" || call.Driver != "" {
		t.Fatalf("volume create request = %+v", call)
	}
	if out := dataAs[protocol.DockerVolume](t, envelopeOf(t, rec)); out.Name != "data" {
		t.Fatalf("volume create payload = %+v", out)
	}

	mgr.calls = nil
	wantAPIError(t, apiWriteBody(t, s, http.MethodPost, apiPathVolumes, apiTestToken,
		[]byte(`{"name":"data","driver":"overlay"}`), nil),
		http.StatusUnprocessableEntity, protocol.CodeDockerUnsupported)
	wantAPIError(t, apiWriteBody(t, s, http.MethodPost, apiPathNetworks, apiTestToken,
		[]byte(`{"name":""}`), nil),
		http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	wantAPIError(t, apiWriteBody(t, s, http.MethodPost, apiPathVolumes, apiTestToken,
		[]byte("{"), nil),
		http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	wantAPIError(t, apiWriteBody(t, s, http.MethodPost, apiPathNetworks, apiTestToken,
		[]byte(`{"name":"edge","extra":true}`), nil),
		http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	if len(mgr.calls) != 0 {
		t.Fatalf("invalid requests reached the backend: %+v", mgr.calls)
	}
}

func TestAPIDockerStorageRemove(t *testing.T) {
	mgr := &dockerStorageManager{data: protocol.DockerNetworkRemoveResult{
		ID: "n1", Name: "bridge", Removed: true,
	}}
	s := newDockerObjectServer(t, mgr)
	target := apiPathNetworks + "/n1?confirm=bridge"
	rec := apiDo(t, s, http.MethodDelete, target, apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("network remove status = %d (%s)", rec.Code, rec.Body)
	}
	if call := storageCall(t, mgr); call.Action != protocol.DockerActionNetworkRemove ||
		call.ID != "n1" || call.Confirm != "bridge" {
		t.Fatalf("network remove request = %+v", call)
	}
	if out := dataAs[protocol.DockerNetworkRemoveResult](t, envelopeOf(t, rec)); out.Name != "bridge" {
		t.Fatalf("network remove payload = %+v", out)
	}

	mgr.calls = nil
	mgr.data = protocol.DockerVolumeRemoveResult{Name: "data", Removed: true}
	rec = apiDo(t, s, http.MethodDelete,
		apiPathVolumes+"/data?confirm=data&force=1", apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("volume remove status = %d (%s)", rec.Code, rec.Body)
	}
	if call := storageCall(t, mgr); call.Action != protocol.DockerActionVolumeRemove ||
		call.ID != "data" || call.Confirm != "data" || !call.Force {
		t.Fatalf("volume remove request = %+v", call)
	}

	if rec := apiDo(t, s, http.MethodDelete, apiPathNetworks+"/n1?confirm=other",
		apiTestToken, ""); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("wrong network confirm status = %d (%s)", rec.Code, rec.Body)
	}
	wantAPIError(t, apiDo(t, s, http.MethodDelete, apiPathVolumes+"/data?confirm=other",
		apiTestToken, ""), http.StatusUnprocessableEntity, protocol.CodeDockerConfirmInvalid)
	wantAPIError(t, apiDo(t, s, http.MethodDelete, apiPathNetworks+"/n1",
		apiTestToken, ""), http.StatusUnprocessableEntity, protocol.CodeDockerConfirmInvalid)
	wantAPIError(t, apiDo(t, s, http.MethodDelete,
		apiPathVolumes+"/data?confirm=data&force=maybe", apiTestToken, ""),
		http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
}

func TestAPIDockerStorageRoutingAndAuth(t *testing.T) {
	s := newDockerObjectServer(t, &dockerStorageManager{})
	wantAPIError(t, apiDo(t, s, http.MethodPost, apiPathNetworks, "", ""),
		http.StatusUnauthorized, "unauthenticated")
	for _, tc := range []struct{ method, path, allow string }{
		{http.MethodPut, apiPathNetworks, "GET, HEAD, POST"},
		{http.MethodDelete, apiPathVolumes, "GET, HEAD, POST"},
		{http.MethodGet, apiPathNetworks + "/bridge", http.MethodDelete},
		{http.MethodPost, apiPathVolumes + "/data", http.MethodDelete},
	} {
		rec := apiDo(t, s, tc.method, tc.path, apiTestToken, "")
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != tc.allow {
			t.Fatalf("%s %s: status = %d, Allow = %q", tc.method, tc.path,
				rec.Code, rec.Header().Get("Allow"))
		}
	}
	for _, path := range []string{
		"/v1/networks/", "/v1/volumes/", "/v1/networks/a/b", "/v1/volumes/%2E%2E",
	} {
		wantAPIError(t, apiDo(t, s, http.MethodDelete, path, apiTestToken, ""),
			http.StatusNotFound, "not_found")
	}
}

func TestAPIDockerStorageUnavailable(t *testing.T) {
	s := newDockerObjectServer(t, nil)
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, apiPathNetworks},
		{http.MethodDelete, apiPathNetworks + "/n1?confirm=bridge"},
		{http.MethodPost, apiPathVolumes},
		{http.MethodDelete, apiPathVolumes + "/data?confirm=data"},
	} {
		wantAPIError(t, apiDo(t, s, tc.method, tc.path, apiTestToken, ""),
			http.StatusServiceUnavailable, protocol.CodeDockerUnavailable)
	}
}

func TestAPIDockerStorageErrorMapping(t *testing.T) {
	mgr := &dockerStorageManager{err: dockerctl.Coded(protocol.CodeDockerContainerNotFound,
		"未找到该 Docker 网络")}
	s := newDockerObjectServer(t, mgr)
	wantAPIError(t, apiDo(t, s, http.MethodDelete, apiPathNetworks+"/n1?confirm=bridge",
		apiTestToken, ""), http.StatusNotFound, protocol.CodeDockerContainerNotFound)
}

func TestAPIDockerStorageApproval(t *testing.T) {
	for tool, want := range map[string]string{
		apiToolDockerNetwork:       apiApprovalRiskWrite,
		apiToolDockerNetworkDelete: apiApprovalRiskDestructive,
		apiToolDockerVolume:        apiApprovalRiskWrite,
		apiToolDockerVolumeDelete:  apiApprovalRiskDestructive,
	} {
		if got := toolRisk(tool); got != want {
			t.Fatalf("toolRisk(%q) = %q, want %q", tool, got, want)
		}
	}
	if writeToolMethod[apiToolDockerNetwork] != http.MethodPost ||
		writeToolMethod[apiToolDockerNetworkDelete] != http.MethodDelete ||
		writeToolMethod[apiToolDockerVolume] != http.MethodPost ||
		writeToolMethod[apiToolDockerVolumeDelete] != http.MethodDelete {
		t.Fatal("storage write methods are registered wrong")
	}

	fx := newApprovalFixture(t)
	mgr := &dockerStorageManager{}
	fx.s.docker = mgr
	approveDockerStorageCreates(t, fx, mgr)
	approveDockerStorageRemovals(t, fx, mgr)
	if n := fx.consumedCount(t); n != 4 {
		t.Fatalf("consumed rows = %d, want the four approved writes only", n)
	}
}

func storageDestructive(c *approvaltoken.Claims) { c.Risk = apiApprovalRiskDestructive }

func approveDockerStorageCreates(t *testing.T, fx *approvalFixture, mgr *dockerStorageManager) {
	t.Helper()
	createBody := []byte(`{"name":"edge","driver":"bridge"}`)
	createToken := fx.mint(t, apiToolDockerNetwork, http.MethodPost, apiPathNetworks,
		createBody, nil)
	if rec := fx.do(t, http.MethodPost, apiPathNetworks, createBody, createToken); rec.Code != http.StatusOK {
		t.Fatalf("approved network create: status = %d (%s)", rec.Code, rec.Body)
	}
	if call := storageCall(t, mgr); call.Action != protocol.DockerActionNetworkCreate ||
		call.Name != "edge" || call.Driver != "bridge" {
		t.Fatalf("approved network create request = %+v", call)
	}

	mgr.calls = nil
	volumeBody := []byte(`{"name":"data"}`)
	volumeToken := fx.mint(t, apiToolDockerVolume, http.MethodPost, apiPathVolumes,
		volumeBody, nil)
	if rec := fx.do(t, http.MethodPost, apiPathVolumes, volumeBody, volumeToken); rec.Code != http.StatusOK {
		t.Fatalf("approved volume create: status = %d (%s)", rec.Code, rec.Body)
	}
	if call := storageCall(t, mgr); call.Action != protocol.DockerActionVolumeCreate ||
		call.Name != "data" {
		t.Fatalf("approved volume create request = %+v", call)
	}
}

func approveDockerStorageRemovals(t *testing.T, fx *approvalFixture, mgr *dockerStorageManager) {
	t.Helper()
	mgr.calls = nil
	removeNet := apiPathNetworks + "/n1?confirm=bridge"
	removeNetToken := fx.mint(t, apiToolDockerNetworkDelete, http.MethodDelete, removeNet,
		nil, storageDestructive)
	if rec := fx.do(t, http.MethodDelete, removeNet, nil, removeNetToken); rec.Code != http.StatusOK {
		t.Fatalf("approved network remove: status = %d (%s)", rec.Code, rec.Body)
	}
	if call := storageCall(t, mgr); call.Action != protocol.DockerActionNetworkRemove ||
		call.Confirm != "bridge" {
		t.Fatalf("approved network remove request = %+v", call)
	}

	mgr.calls = nil
	removeVol := apiPathVolumes + "/data?confirm=data"
	removeVolToken := fx.mint(t, apiToolDockerVolumeDelete, http.MethodDelete, removeVol,
		nil, storageDestructive)
	if rec := fx.do(t, http.MethodDelete, removeVol, nil, removeVolToken); rec.Code != http.StatusOK {
		t.Fatalf("approved volume remove: status = %d (%s)", rec.Code, rec.Body)
	}
	if call := storageCall(t, mgr); call.Action != protocol.DockerActionVolumeRemove ||
		call.Confirm != "data" {
		t.Fatalf("approved volume remove request = %+v", call)
	}

	// A destructive removal whose confirm is missing or whose token names the
	// other risk class is refused before the token is spent.
	noConfirm := apiPathNetworks + "/n1"
	noConfirmToken := fx.mint(t, apiToolDockerNetworkDelete, http.MethodDelete, noConfirm,
		nil, storageDestructive)
	wantAPIError(t, fx.do(t, http.MethodDelete, noConfirm, nil, noConfirmToken),
		http.StatusUnprocessableEntity, codeArgsInvalid)
	writeToken := fx.mint(t, apiToolDockerVolumeDelete, http.MethodDelete, removeVol, nil, nil)
	wantAPIError(t, fx.do(t, http.MethodDelete, removeVol, nil, writeToken),
		http.StatusForbidden, codeApprovalRiskMismatch)
}

// TestAPIDockerStorageNamePath covers the one-segment rule directly.
func TestAPIDockerStorageNamePath(t *testing.T) {
	cases := []struct {
		raw  string
		want string
		ok   bool
	}{
		{"/v1/volumes/data", "data", true},
		{"/v1/volumes/Data_1.2", "Data_1.2", true},
		{"/v1/volumes/n%2D1", "n-1", true},
		{"/v1/volumes/", "", false},
		{"/v1/volumes/a/b", "", false},
		{"/v1/volumes/%2E%2E", "", false},
		{"/v1/volumes/a%2Fb", "", false},
		{"/v1/volumes/a\\b", "", false},
		{"/v1/volumes/a%3Fb", "", false},
	}
	for _, tc := range cases {
		req := newStoragePathRequest(t, tc.raw)
		got, ok := dockerStorageNameFromPath(req, "/v1/volumes")
		if ok != tc.ok || got != tc.want {
			t.Fatalf("dockerStorageNameFromPath(%q) = %q, %v; want %q, %v",
				tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

func newStoragePathRequest(t *testing.T, raw string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodDelete, raw, nil)
	if err != nil {
		t.Fatalf("new request %q: %v", raw, err)
	}
	return req
}
