package agentcore

// P4a-8 pull route tests: POST /v1/images/pull/start answers 202 with the
// first progress snapshot, GET /v1/images/pull/status is a read, and
// POST /v1/images/pull/cancel either returns the canceled snapshot or the
// backend's 409. The synchronous POST /v1/images/pull stays routable. The
// approval test proves the two tool ids and that status spends no token.

import (
	"context"
	"net/http"
	"testing"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

type dockerPullRouteManager struct {
	calls    []protocol.DockerManageRequest
	progress protocol.DockerPullProgress
	err      error
}

func (f *dockerPullRouteManager) Do(_ context.Context, req protocol.DockerManageRequest) (any, error) {
	f.calls = append(f.calls, req)
	if f.err != nil {
		return f.progress, f.err
	}
	return f.progress, nil
}

func pullCall(t *testing.T, mgr *dockerPullRouteManager, n int) protocol.DockerManageRequest {
	t.Helper()
	if len(mgr.calls) != n {
		t.Fatalf("manager calls = %d, want %d", len(mgr.calls), n)
	}
	return mgr.calls[n-1]
}

func pullTestProgress() protocol.DockerPullProgress {
	return protocol.DockerPullProgress{
		Reference:   "alpine:3.20",
		Running:     true,
		Phase:       protocol.DockerPullPhaseDownloading,
		Percent:     42.5,
		LayersTotal: 3,
		LayersDone:  1,
	}
}

func TestAPIDockerPullStart(t *testing.T) {
	progress := pullTestProgress()
	mgr := &dockerPullRouteManager{progress: progress}
	s := newDockerObjectServer(t, mgr)
	body := jsonBytes(t, map[string]string{"reference": progress.Reference})

	rec := apiWriteBody(t, s, http.MethodPost, apiPathImagesPullStart, apiTestToken, body, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("start status = %d, want 202 (%s)", rec.Code, rec.Body)
	}
	call := pullCall(t, mgr, 1)
	if call.Action != protocol.DockerActionPullStart || call.Reference != progress.Reference {
		t.Fatalf("start request = %+v", call)
	}
	out := dataAs[protocol.DockerPullProgress](t, envelopeOf(t, rec))
	if out.Reference != progress.Reference || !out.Running ||
		out.Percent != 42.5 || out.LayersTotal != 3 {
		t.Fatalf("start payload = %+v", out)
	}
}

func TestAPIDockerPullStatusCancel(t *testing.T) {
	progress := pullTestProgress()
	mgr := &dockerPullRouteManager{
		progress: protocol.DockerPullProgress{
			Reference: progress.Reference, Canceled: true, Error: "镜像拉取已取消",
		},
	}
	s := newDockerObjectServer(t, mgr)

	rec := apiGet(t, s, apiPathImagesPullStatus, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if call := pullCall(t, mgr, 1); call.Action != protocol.DockerActionPullStatus {
		t.Fatalf("status request = %+v", call)
	}
	if out := dataAs[protocol.DockerPullProgress](t, envelopeOf(t, rec)); !out.Canceled {
		t.Fatalf("status payload = %+v", out)
	}

	rec = apiWriteBody(t, s, http.MethodPost, apiPathImagesPullCancel, apiTestToken, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if call := pullCall(t, mgr, 2); call.Action != protocol.DockerActionPullCancel {
		t.Fatalf("cancel request = %+v", call)
	}
	if out := dataAs[protocol.DockerPullProgress](t, envelopeOf(t, rec)); !out.Canceled {
		t.Fatalf("cancel payload = %+v", out)
	}
}

func TestAPIDockerPullConflicts(t *testing.T) {
	mgr := &dockerPullRouteManager{
		err: dockerctl.Coded(protocol.CodeDockerConflict, "当前没有正在进行的镜像拉取"),
	}
	s := newDockerObjectServer(t, mgr)
	body := jsonBytes(t, map[string]string{"reference": "alpine:3.20"})

	wantAPIError(t, apiWriteBody(t, s, http.MethodPost, apiPathImagesPullStart,
		apiTestToken, body, nil), http.StatusConflict, protocol.CodeDockerConflict)
	wantAPIError(t, apiWriteBody(t, s, http.MethodPost, apiPathImagesPullCancel,
		apiTestToken, nil, nil), http.StatusConflict, protocol.CodeDockerConflict)
	if len(mgr.calls) != 2 {
		t.Fatalf("manager calls = %d, want start and cancel", len(mgr.calls))
	}
}

func TestAPIDockerPullValidation(t *testing.T) {
	mgr := &dockerPullRouteManager{}
	s := newDockerObjectServer(t, mgr)
	cases := []struct {
		name string
		body []byte
		code string
	}{
		{"empty body", nil, protocol.CodeDockerImageInvalid},
		{"empty reference", []byte(`{"reference":""}`), protocol.CodeDockerImageInvalid},
		{"bad reference", []byte(`{"reference":"../evil"}`), protocol.CodeDockerImageInvalid},
		{"unknown field", []byte(`{"reference":"alpine:3.20","force":true}`),
			protocol.CodeDockerRequestInvalid},
		{"wrong action field", []byte(`{"reference":"alpine:3.20","tag":"latest"}`),
			protocol.CodeDockerRequestInvalid},
		{"trailing value", []byte(`{"reference":"alpine:3.20"} {}`),
			protocol.CodeDockerRequestInvalid},
		{"broken json", []byte(`{`), protocol.CodeDockerRequestInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantAPIError(t, apiWriteBody(t, s, http.MethodPost, apiPathImagesPullStart,
				apiTestToken, tc.body, nil), http.StatusUnprocessableEntity, tc.code)
		})
	}
	if len(mgr.calls) != 0 {
		t.Fatalf("invalid requests reached the backend: %+v", mgr.calls)
	}
}

func TestAPIDockerPullRouting(t *testing.T) {
	s := newDockerObjectServer(t, &dockerPullRouteManager{})
	cases := []struct {
		method, path, allow string
	}{
		{http.MethodGet, apiPathImagesPullStart, http.MethodPost},
		{http.MethodPut, apiPathImagesPullStart, http.MethodPost},
		{http.MethodPost, apiPathImagesPullStatus, http.MethodGet},
		{http.MethodPut, apiPathImagesPullStatus, http.MethodGet},
		{http.MethodGet, apiPathImagesPullCancel, http.MethodPost},
		{http.MethodDelete, apiPathImagesPullCancel, http.MethodPost},
		{http.MethodGet, apiPathImagesPullStart + "/extra", http.MethodDelete},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			rec := apiDo(t, s, tc.method, tc.path, apiTestToken, "")
			if rec.Code != http.StatusMethodNotAllowed ||
				rec.Header().Get("Allow") != tc.allow {
				t.Fatalf("status = %d, Allow = %q, want 405 %q (%s)",
					rec.Code, rec.Header().Get("Allow"), tc.allow, rec.Body)
			}
		})
	}
	// Authentication runs before routing: no token is 401, not 405.
	wantAPIError(t, apiDo(t, s, http.MethodPost, apiPathImagesPullStart, "", ""),
		http.StatusUnauthorized, "unauthenticated")
}

func TestAPIDockerPullUnavailable(t *testing.T) {
	s := newDockerObjectServer(t, nil)
	body := jsonBytes(t, map[string]string{"reference": "alpine:3.20"})
	for _, tc := range []struct {
		method, path string
		body         []byte
	}{
		{http.MethodPost, apiPathImagesPullStart, body},
		{http.MethodGet, apiPathImagesPullStatus, nil},
		{http.MethodPost, apiPathImagesPullCancel, nil},
	} {
		wantAPIError(t, apiWriteBody(t, s, tc.method, tc.path, apiTestToken, tc.body, nil),
			http.StatusServiceUnavailable, protocol.CodeDockerUnavailable)
	}
}

// TestAPIDockerPullSyncCoexistence keeps the original sync route beside the
// async triple: the same action word with a deeper path is a different route.
func TestAPIDockerPullSyncCoexistence(t *testing.T) {
	mgr := &dockerObjectManager{data: protocol.DockerPullResult{
		Reference: "alpine:3.20", Status: "Downloaded",
	}}
	s := newDockerObjectServer(t, mgr)
	body := jsonBytes(t, map[string]string{"reference": "alpine:3.20"})

	rec := apiWriteBody(t, s, http.MethodPost, apiPathImagesPull, apiTestToken, body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("sync pull status = %d (%s)", rec.Code, rec.Body)
	}
	if call := objectCall(t, mgr); call.Action != protocol.DockerActionPull ||
		call.Reference != "alpine:3.20" {
		t.Fatalf("sync pull request = %+v", call)
	}
}

func TestAPIDockerPullApproval(t *testing.T) {
	if toolRisk(apiToolDockerImagePull) != apiApprovalRiskWrite ||
		toolRisk(apiToolDockerImagePullCancel) != apiApprovalRiskWrite {
		t.Fatal("docker.image.pull and docker.image.pull.cancel must be write")
	}
	if writeToolMethod[apiToolDockerImagePull] != http.MethodPost ||
		writeToolMethod[apiToolDockerImagePullCancel] != http.MethodPost {
		t.Fatal("pull write methods are registered wrong")
	}

	fx := newApprovalFixture(t)
	mgr := &dockerPullRouteManager{progress: pullTestProgress()}
	fx.s.docker = mgr
	body := jsonBytes(t, map[string]string{"reference": "alpine:3.20"})

	startToken := fx.mint(t, apiToolDockerImagePull, http.MethodPost,
		apiPathImagesPullStart, body, nil)
	if rec := fx.do(t, http.MethodPost, apiPathImagesPullStart, body, startToken); rec.Code != http.StatusAccepted {
		t.Fatalf("approved start: status = %d (%s)", rec.Code, rec.Body)
	}
	if call := pullCall(t, mgr, 1); call.Action != protocol.DockerActionPullStart ||
		call.Reference != "alpine:3.20" {
		t.Fatalf("approved start request = %+v", call)
	}

	// Status is a read: no token, no consumed row.
	if rec := fx.do(t, http.MethodGet, apiPathImagesPullStatus, nil, ""); rec.Code != http.StatusOK {
		t.Fatalf("status: code = %d (%s)", rec.Code, rec.Body)
	}
	if call := pullCall(t, mgr, 2); call.Action != protocol.DockerActionPullStatus {
		t.Fatalf("status request = %+v", call)
	}

	cancelToken := fx.mint(t, apiToolDockerImagePullCancel, http.MethodPost,
		apiPathImagesPullCancel, nil, nil)
	if rec := fx.do(t, http.MethodPost, apiPathImagesPullCancel, nil, cancelToken); rec.Code != http.StatusOK {
		t.Fatalf("approved cancel: status = %d (%s)", rec.Code, rec.Body)
	}
	if call := pullCall(t, mgr, 3); call.Action != protocol.DockerActionPullCancel {
		t.Fatalf("approved cancel request = %+v", call)
	}
	if n := fx.consumedCount(t); n != 2 {
		t.Fatalf("consumed rows = %d, want start and cancel", n)
	}
}

func TestAPIDockerPullApprovalRejects(t *testing.T) {
	fx := newApprovalFixture(t)
	mgr := &dockerPullRouteManager{}
	fx.s.docker = mgr
	body := jsonBytes(t, map[string]string{"reference": "alpine:3.20"})

	wantAPIError(t, fx.do(t, http.MethodPost, apiPathImagesPullStart, body, ""),
		http.StatusForbidden, codeApprovalRequired)
	otherTool := fx.mint(t, apiToolDockerImagePullCancel, http.MethodPost,
		apiPathImagesPullStart, body, nil)
	wantAPIError(t, fx.do(t, http.MethodPost, apiPathImagesPullStart, body, otherTool),
		http.StatusForbidden, codeApprovalToolMismatch)
	wrongBody := jsonBytes(t, map[string]string{"reference": "alpine:3.21"})
	wrongBodyToken := fx.mint(t, apiToolDockerImagePull, http.MethodPost,
		apiPathImagesPullStart, wrongBody, nil)
	wantAPIError(t, fx.do(t, http.MethodPost, apiPathImagesPullStart, body, wrongBodyToken),
		http.StatusForbidden, codeApprovalArgsMismatch)
	wantAPIError(t, fx.do(t, http.MethodPost, apiPathImagesPullCancel, nil, ""),
		http.StatusForbidden, codeApprovalRequired)
	if len(mgr.calls) != 0 {
		t.Fatalf("rejected approvals reached the backend: %+v", mgr.calls)
	}
}
