package agentcore

// P4a-7b route tests: the fake dockerManager proves what the HTTP layer passes
// on, while the handler's own code decides validation, confirm and response
// shape. Real-token approval tests live at the end of this file.

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/approvaltoken"
	"saopanel/pkg/protocol"
)

// dockerObjectManager is the fixture backend for images, networks and volumes.
// It repeats the backend's own confirm checks so a mistyped confirmation fails
// like dockerctl does even when the test server runs with the gate disabled.
type dockerObjectManager struct {
	calls []protocol.DockerManageRequest
	data  any
	err   error
}

func (f *dockerObjectManager) Do(_ context.Context, req protocol.DockerManageRequest) (any, error) {
	f.calls = append(f.calls, req)
	if f.err != nil {
		return nil, f.err
	}
	switch req.Action {
	case protocol.DockerActionImageRemove:
		if req.Confirm != req.Reference {
			return nil, dockerctl.Coded(protocol.CodeDockerConfirmInvalid, "请准确输入镜像引用确认删除")
		}
	case protocol.DockerActionPrune:
		if req.Confirm != "PRUNE" {
			return nil, dockerctl.Coded(protocol.CodeDockerConfirmInvalid, "请输入 PRUNE 确认清理悬空镜像")
		}
	}
	return f.data, nil
}

func newDockerObjectServer(t *testing.T, mgr dockerManager) *APIServer {
	t.Helper()
	s, _ := newTestAPIServer(t, APIOptions{})
	s.docker = mgr
	return s
}

func objectCall(t *testing.T, mgr *dockerObjectManager) protocol.DockerManageRequest {
	t.Helper()
	if len(mgr.calls) != 1 {
		t.Fatalf("manager calls = %d, want 1", len(mgr.calls))
	}
	return mgr.calls[0]
}

func TestAPIDockerImageList(t *testing.T) {
	mgr := &dockerObjectManager{data: protocol.DockerImageList{
		Images: []protocol.DockerImage{{ID: "sha256:1", RepoTags: []string{"nginx:1.25"}}},
		Count:  1, Total: 2,
	}}
	s := newDockerObjectServer(t, mgr)
	rec := apiGet(t, s, apiPathImages, url.Values{"query": {"nginx"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if call := objectCall(t, mgr); call.Action != protocol.DockerActionImages ||
		call.Query != "nginx" || call.All {
		t.Fatalf("request = %+v", call)
	}
	if out := dataAs[protocol.DockerImageList](t, envelopeOf(t, rec)); out.Count != 1 ||
		out.Total != 2 || out.Images[0].RepoTags[0] != "nginx:1.25" {
		t.Fatalf("list payload = %+v", out)
	}

	// all=1 has no dockerctl equivalent; refusing beats ignoring it.
	wantAPIError(t, apiGet(t, s, apiPathImages, url.Values{"all": {"1"}}),
		http.StatusUnprocessableEntity, protocol.CodeDockerUnsupported)
	wantAPIError(t, apiGet(t, s, apiPathImages, url.Values{"all": {"maybe"}}),
		http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
}

func TestAPIDockerNetworkVolumeList(t *testing.T) {
	mgr := &dockerObjectManager{data: protocol.DockerNetworkList{
		Networks: []protocol.DockerNetwork{{ID: "n1", Name: "bridge", Driver: "bridge"}},
		Count:    1, Total: 1,
	}}
	s := newDockerObjectServer(t, mgr)
	rec := apiGet(t, s, apiPathNetworks, url.Values{"query": {"bridge"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("networks status = %d (%s)", rec.Code, rec.Body)
	}
	if call := objectCall(t, mgr); call.Action != protocol.DockerActionNetworks ||
		call.Query != "bridge" {
		t.Fatalf("networks request = %+v", call)
	}
	if out := dataAs[protocol.DockerNetworkList](t, envelopeOf(t, rec)); out.Networks[0].Name != "bridge" {
		t.Fatalf("networks payload = %+v", out)
	}

	mgr.calls = nil
	mgr.data = protocol.DockerVolumeList{
		Volumes: []protocol.DockerVolume{{Name: "data", Driver: "local"}},
		Count:   1, Total: 1,
	}
	rec = apiGet(t, s, apiPathVolumes, url.Values{"query": {"data"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("volumes status = %d (%s)", rec.Code, rec.Body)
	}
	if call := objectCall(t, mgr); call.Action != protocol.DockerActionVolumes ||
		call.Query != "data" {
		t.Fatalf("volumes request = %+v", call)
	}
	if out := dataAs[protocol.DockerVolumeList](t, envelopeOf(t, rec)); out.Volumes[0].Name != "data" {
		t.Fatalf("volumes payload = %+v", out)
	}
}

func TestAPIDockerImageRemove(t *testing.T) {
	mgr := &dockerObjectManager{data: protocol.DockerImageRemoveResult{
		Reference: "nginx:1.25", Deleted: []string{"sha256:1"},
	}}
	s := newDockerObjectServer(t, mgr)
	target := apiPathImages + "/nginx:1.25?confirm=nginx:1.25&force=1"
	rec := apiDo(t, s, http.MethodDelete, target, apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if call := objectCall(t, mgr); call.Action != protocol.DockerActionImageRemove ||
		call.Reference != "nginx:1.25" || call.Confirm != "nginx:1.25" || !call.Force {
		t.Fatalf("request = %+v", call)
	}
	if out := dataAs[protocol.DockerImageRemoveResult](t, envelopeOf(t, rec)); out.Reference != "nginx:1.25" {
		t.Fatalf("payload = %+v", out)
	}

	// A registry-qualified reference sent as one encoded segment decodes into
	// the same reference the backend validates.
	mgr.calls = nil
	ref := "registry.example.com/team/app:1.0"
	encoded := apiPathImages + "/registry.example.com%2Fteam%2Fapp:1.0?confirm=" +
		url.QueryEscape(ref)
	if rec := apiDo(t, s, http.MethodDelete, encoded, apiTestToken, ""); rec.Code != http.StatusOK {
		t.Fatalf("encoded ref status = %d (%s)", rec.Code, rec.Body)
	}
	if call := objectCall(t, mgr); call.Reference != ref || call.Confirm != ref {
		t.Fatalf("encoded request = %+v", call)
	}

	wantAPIError(t, apiDo(t, s, http.MethodDelete, apiPathImages+"/nginx:1.25",
		apiTestToken, ""), http.StatusUnprocessableEntity, protocol.CodeDockerConfirmInvalid)
	wantAPIError(t, apiDo(t, s, http.MethodDelete,
		apiPathImages+"/nginx:1.25?confirm=other", apiTestToken, ""),
		http.StatusUnprocessableEntity, protocol.CodeDockerConfirmInvalid)
	wantAPIError(t, apiDo(t, s, http.MethodDelete,
		apiPathImages+"/nginx:1.25?confirm=nginx:1.25&force=maybe", apiTestToken, ""),
		http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	wantAPIError(t, apiGet(t, s, apiPathImages+"/nginx:1.25", nil),
		http.StatusMethodNotAllowed, "method_not_allowed")
	wantAPIError(t, apiDo(t, s, http.MethodDelete, apiPathImages+"/", apiTestToken, ""),
		http.StatusNotFound, "not_found")
}

func TestAPIDockerImagePrune(t *testing.T) {
	mgr := &dockerObjectManager{data: protocol.DockerPruneResult{
		Deleted: []string{"sha256:1"}, SpaceReclaimed: 1024,
	}}
	s := newDockerObjectServer(t, mgr)
	rec := apiDo(t, s, http.MethodPost, apiPathImages+"/prune?confirm=prune", apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if call := objectCall(t, mgr); call.Action != protocol.DockerActionPrune ||
		call.Confirm != "PRUNE" || call.All {
		t.Fatalf("request = %+v", call)
	}
	if out := dataAs[protocol.DockerPruneResult](t, envelopeOf(t, rec)); out.SpaceReclaimed != 1024 {
		t.Fatalf("payload = %+v", out)
	}

	wantAPIError(t, apiDo(t, s, http.MethodPost, apiPathImages+"/prune", apiTestToken, ""),
		http.StatusUnprocessableEntity, protocol.CodeDockerConfirmInvalid)
	wantAPIError(t, apiDo(t, s, http.MethodPost,
		apiPathImages+"/prune?confirm=drop", apiTestToken, ""),
		http.StatusUnprocessableEntity, protocol.CodeDockerConfirmInvalid)
	wantAPIError(t, apiDo(t, s, http.MethodPost,
		apiPathImages+"/prune?confirm=prune&all=1", apiTestToken, ""),
		http.StatusUnprocessableEntity, protocol.CodeDockerUnsupported)
	wantAPIError(t, apiGet(t, s, apiPathImages+"/prune", nil),
		http.StatusMethodNotAllowed, "method_not_allowed")
}

func TestAPIDockerImagePull(t *testing.T) {
	mgr := &dockerObjectManager{data: protocol.DockerPullResult{
		Reference: "nginx:1.25", Status: "Downloaded", Digest: "sha256:1",
	}}
	s := newDockerObjectServer(t, mgr)
	target := apiPathImages + "/pull"
	rec := apiWriteBody(t, s, http.MethodPost, target, apiTestToken,
		jsonBytes(t, map[string]string{"reference": "nginx:1.25"}), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if call := objectCall(t, mgr); call.Action != protocol.DockerActionPull ||
		call.Reference != "nginx:1.25" {
		t.Fatalf("request = %+v", call)
	}
	if out := dataAs[protocol.DockerPullResult](t, envelopeOf(t, rec)); out.Status != "Downloaded" {
		t.Fatalf("payload = %+v", out)
	}

	wantAPIError(t, apiWriteBody(t, s, http.MethodPost, target, apiTestToken,
		jsonBytes(t, map[string]string{}), nil),
		http.StatusUnprocessableEntity, protocol.CodeDockerImageInvalid)
	wantAPIError(t, apiWriteBody(t, s, http.MethodPost, target, apiTestToken,
		[]byte(`{"reference":"nginx:1.25","tag":"latest"}`), nil),
		http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	wantAPIError(t, apiWriteBody(t, s, http.MethodPost, target, apiTestToken,
		[]byte("{"), nil), http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	wantAPIError(t, apiDo(t, s, http.MethodGet, target, apiTestToken, ""),
		http.StatusMethodNotAllowed, "method_not_allowed")
}

func TestAPIDockerObjectsRoutingAndAuth(t *testing.T) {
	s := newDockerObjectServer(t, &dockerObjectManager{})
	wantAPIError(t, apiDo(t, s, http.MethodGet, apiPathImages, "", ""),
		http.StatusUnauthorized, "unauthenticated")
	for _, tc := range []struct{ method, path, allow string }{
		{http.MethodPost, apiPathImages, http.MethodGet},
		{http.MethodDelete, apiPathImages, http.MethodGet},
		{http.MethodDelete, apiPathVolumes, "GET, HEAD, POST"},
		{http.MethodPut, apiPathImages + "/nginx:1.25", http.MethodDelete},
		{http.MethodGet, apiPathImages + "/pull", http.MethodPost},
	} {
		rec := apiDo(t, s, tc.method, tc.path, apiTestToken, "")
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != tc.allow {
			t.Fatalf("%s %s: status = %d, Allow = %q", tc.method, tc.path,
				rec.Code, rec.Header().Get("Allow"))
		}
	}
	for _, path := range []string{
		"/v1/images/", "/v1/networks/", "/v1/volumes/", "/v1/imagesX",
	} {
		wantAPIError(t, apiGet(t, s, path, nil), http.StatusNotFound, "not_found")
	}
}

func TestAPIDockerObjectsUnavailable(t *testing.T) {
	s := newDockerObjectServer(t, nil)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, apiPathImages},
		{http.MethodGet, apiPathNetworks},
		{http.MethodGet, apiPathVolumes},
		{http.MethodPost, apiPathImages + "/pull"},
		{http.MethodPost, apiPathImages + "/prune?confirm=prune"},
		{http.MethodDelete, apiPathImages + "/nginx?confirm=nginx"},
	} {
		wantAPIError(t, apiDo(t, s, tc.method, tc.path, apiTestToken, ""),
			http.StatusServiceUnavailable, protocol.CodeDockerUnavailable)
	}
}

func TestAPIDockerObjectsErrorMapping(t *testing.T) {
	mgr := &dockerObjectManager{err: dockerctl.Coded(protocol.CodeDockerImageNotFound, "镜像不存在")}
	s := newDockerObjectServer(t, mgr)
	wantAPIError(t, apiGet(t, s, apiPathImages, nil), http.StatusNotFound,
		protocol.CodeDockerImageNotFound)
}

func TestAPIDockerImageApproval(t *testing.T) {
	if toolRisk(apiToolDockerImageRemove) != apiApprovalRiskDestructive ||
		toolRisk(apiToolDockerImagePrune) != apiApprovalRiskDestructive {
		t.Fatal("image remove/prune must be destructive")
	}
	if toolRisk(apiToolDockerImagePull) != apiApprovalRiskWrite {
		t.Fatal("docker.image.pull must be write")
	}
	if writeToolMethod[apiToolDockerImagePull] != http.MethodPost ||
		writeToolMethod[apiToolDockerImageRemove] != http.MethodDelete ||
		writeToolMethod[apiToolDockerImagePrune] != http.MethodPost {
		t.Fatal("image write methods are registered wrong")
	}

	fx := newApprovalFixture(t)
	mgr := &dockerObjectManager{data: protocol.DockerImageRemoveResult{
		Reference: "nginx:1.25", Deleted: []string{"sha256:1"},
	}}
	fx.s.docker = mgr
	destructive := func(c *approvaltoken.Claims) { c.Risk = apiApprovalRiskDestructive }

	remove := apiPathImages + "/nginx:1.25?confirm=nginx:1.25"
	removeToken := fx.mint(t, apiToolDockerImageRemove, http.MethodDelete, remove, nil, destructive)
	if rec := fx.do(t, http.MethodDelete, remove, nil, removeToken); rec.Code != http.StatusOK {
		t.Fatalf("approved remove: status = %d (%s)", rec.Code, rec.Body)
	}
	if call := objectCall(t, mgr); call.Confirm != "nginx:1.25" {
		t.Fatalf("approved remove request = %+v", call)
	}

	// The approval gate enforces the same confirm rule as dockerctl before the
	// token is spent, and a token for another risk class is refused outright.
	noConfirm := apiPathImages + "/nginx:1.25"
	noConfirmToken := fx.mint(t, apiToolDockerImageRemove, http.MethodDelete,
		noConfirm, nil, destructive)
	wantAPIError(t, fx.do(t, http.MethodDelete, noConfirm, nil, noConfirmToken),
		http.StatusUnprocessableEntity, codeArgsInvalid)
	writeToken := fx.mint(t, apiToolDockerImageRemove, http.MethodDelete, remove, nil, nil)
	wantAPIError(t, fx.do(t, http.MethodDelete, remove, nil, writeToken),
		http.StatusForbidden, codeApprovalRiskMismatch)

	// Only the approved remove consumed a token; the two rejected requests
	// spent nothing.
	if n := fx.consumedCount(t); n != 1 {
		t.Fatalf("consumed rows = %d, want 1", n)
	}
}

func TestAPIDockerImagePrunePullApproval(t *testing.T) {
	fx := newApprovalFixture(t)
	mgr := &dockerObjectManager{data: protocol.DockerPruneResult{
		Deleted: []string{"sha256:2"}, SpaceReclaimed: 2048,
	}}
	fx.s.docker = mgr
	destructive := func(c *approvaltoken.Claims) { c.Risk = apiApprovalRiskDestructive }

	prune := apiPathImages + "/prune?confirm=prune"
	pruneToken := fx.mint(t, apiToolDockerImagePrune, http.MethodPost, prune, nil, destructive)
	if rec := fx.do(t, http.MethodPost, prune, nil, pruneToken); rec.Code != http.StatusOK {
		t.Fatalf("approved prune: status = %d (%s)", rec.Code, rec.Body)
	}
	if call := objectCall(t, mgr); call.Confirm != "PRUNE" ||
		call.Action != protocol.DockerActionPrune {
		t.Fatalf("approved prune request = %+v", call)
	}
	wrongConfirm := apiPathImages + "/prune?confirm=drop"
	wrongToken := fx.mint(t, apiToolDockerImagePrune, http.MethodPost, wrongConfirm, nil, destructive)
	wantAPIError(t, fx.do(t, http.MethodPost, wrongConfirm, nil, wrongToken),
		http.StatusUnprocessableEntity, codeArgsInvalid)

	mgr.calls = nil
	mgr.data = protocol.DockerPullResult{Reference: "nginx:1.25", Status: "Downloaded"}
	body := jsonBytes(t, map[string]string{"reference": "nginx:1.25"})
	pull := apiPathImages + "/pull"
	pullToken := fx.mint(t, apiToolDockerImagePull, http.MethodPost, pull, body, nil)
	if rec := fx.do(t, http.MethodPost, pull, body, pullToken); rec.Code != http.StatusOK {
		t.Fatalf("approved pull: status = %d (%s)", rec.Code, rec.Body)
	}
	if call := objectCall(t, mgr); call.Reference != "nginx:1.25" {
		t.Fatalf("approved pull request = %+v", call)
	}

	// Prune and pull consumed a token; the mistyped prune spent nothing.
	if n := fx.consumedCount(t); n != 2 {
		t.Fatalf("consumed rows = %d, want 2", n)
	}
}
