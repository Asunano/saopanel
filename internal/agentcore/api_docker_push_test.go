package agentcore

// P4a-9 push route tests: POST /v1/images/push starts one push and answers
// 202, GET /v1/images/push/status is a read, and POST /v1/images/push/cancel
// either returns the canceled snapshot or the backend's 409. The fake manager
// proves what the HTTP layer passes on; the approval test proves the two tool
// ids and that the password never reaches a response or audit row.

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

type dockerPushRouteManager struct {
	calls []protocol.DockerManageRequest

	startProgress  protocol.DockerPushProgress
	statusProgress protocol.DockerPushProgress
	cancelProgress protocol.DockerPushProgress

	startErr  error
	statusErr error
	cancelErr error
}

func (f *dockerPushRouteManager) Do(_ context.Context, req protocol.DockerManageRequest) (any, error) {
	f.calls = append(f.calls, req)
	switch req.Action {
	case protocol.DockerActionImagePush:
		if f.startErr != nil {
			return f.startProgress, f.startErr
		}
		return f.startProgress, nil
	case protocol.DockerActionPushStatus:
		if f.statusErr != nil {
			return f.statusProgress, f.statusErr
		}
		return f.statusProgress, nil
	case protocol.DockerActionPushCancel:
		if f.cancelErr != nil {
			return f.cancelProgress, f.cancelErr
		}
		return f.cancelProgress, nil
	default:
		return nil, dockerctl.Coded(protocol.CodeDockerUnsupported, "不支持的 Docker 操作")
	}
}

func pushCall(t *testing.T, mgr *dockerPushRouteManager, n int) protocol.DockerManageRequest {
	t.Helper()
	if len(mgr.calls) != n {
		t.Fatalf("manager calls = %d, want %d", len(mgr.calls), n)
	}
	return mgr.calls[n-1]
}

func pushTestProgress() protocol.DockerPushProgress {
	return protocol.DockerPushProgress{
		Reference:   "registry.example.com/team/app:1.0",
		Registry:    "registry.example.com",
		Running:     true,
		Phase:       protocol.DockerPushPhasePushing,
		Percent:     42.5,
		LayersTotal: 3,
		LayersDone:  1,
	}
}

func TestAPIDockerPushStart(t *testing.T) {
	progress := pushTestProgress()
	mgr := &dockerPushRouteManager{startProgress: progress}
	s := newDockerObjectServer(t, mgr)
	body := jsonBytes(t, map[string]string{
		"reference": progress.Reference,
		"username":  "alice",
		"password":  "s3cr3t-push-password",
	})

	rec := apiWriteBody(t, s, http.MethodPost, apiPathImagesPush, apiTestToken, body, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("start status = %d, want 202 (%s)", rec.Code, rec.Body)
	}
	call := pushCall(t, mgr, 1)
	if call.Action != protocol.DockerActionImagePush ||
		call.Reference != progress.Reference || call.Username != "alice" ||
		call.Password != "s3cr3t-push-password" {
		t.Fatalf("start request = %+v", call)
	}
	out := dataAs[protocol.DockerPushProgress](t, envelopeOf(t, rec))
	if out.Reference != progress.Reference || out.Percent != 42.5 || out.LayersTotal != 3 {
		t.Fatalf("start payload = %+v", out)
	}
	if strings.Contains(rec.Body.String(), "s3cr3t-push-password") {
		t.Fatalf("start response leaks the password: %s", rec.Body)
	}
}

func TestAPIDockerPushStatusCancel(t *testing.T) {
	progress := pushTestProgress()
	mgr := &dockerPushRouteManager{
		statusProgress: progress,
		cancelProgress: protocol.DockerPushProgress{
			Reference: progress.Reference, Canceled: true, Error: "镜像推送已取消",
		},
	}
	s := newDockerObjectServer(t, mgr)

	rec := apiGet(t, s, apiPathImagesPushStatus, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if call := pushCall(t, mgr, 1); call.Action != protocol.DockerActionPushStatus {
		t.Fatalf("status request = %+v", call)
	}
	if out := dataAs[protocol.DockerPushProgress](t, envelopeOf(t, rec)); !out.Running {
		t.Fatalf("status payload = %+v", out)
	}

	rec = apiWriteBody(t, s, http.MethodPost, apiPathImagesPushCancel, apiTestToken, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if call := pushCall(t, mgr, 2); call.Action != protocol.DockerActionPushCancel {
		t.Fatalf("cancel request = %+v", call)
	}
	if out := dataAs[protocol.DockerPushProgress](t, envelopeOf(t, rec)); !out.Canceled {
		t.Fatalf("cancel payload = %+v", out)
	}
}

func TestAPIDockerPushConflicts(t *testing.T) {
	busy := dockerctl.Coded(protocol.CodeDockerConflict, "已经有一个镜像推送在进行")
	mgr := &dockerPushRouteManager{
		startProgress: protocol.DockerPushProgress{
			Reference: "registry.example.com/team/app:1.0", Running: true,
		},
		startErr:       busy,
		cancelErr:      dockerctl.Coded(protocol.CodeDockerConflict, "当前没有正在进行的镜像推送"),
		cancelProgress: protocol.DockerPushProgress{},
	}
	s := newDockerObjectServer(t, mgr)
	body := jsonBytes(t, map[string]string{"reference": "registry.example.com/team/app:1.0"})

	wantAPIError(t, apiWriteBody(t, s, http.MethodPost, apiPathImagesPush,
		apiTestToken, body, nil), http.StatusConflict, protocol.CodeDockerConflict)
	wantAPIError(t, apiWriteBody(t, s, http.MethodPost, apiPathImagesPushCancel,
		apiTestToken, nil, nil), http.StatusConflict, protocol.CodeDockerConflict)
	if len(mgr.calls) != 2 {
		t.Fatalf("manager calls = %d, want start and cancel", len(mgr.calls))
	}
}

func TestAPIDockerPushValidation(t *testing.T) {
	mgr := &dockerPushRouteManager{}
	s := newDockerObjectServer(t, mgr)
	cases := []struct {
		name string
		body []byte
		code string
	}{
		{"empty body", nil, protocol.CodeDockerImageInvalid},
		{"empty reference", []byte(`{"reference":""}`), protocol.CodeDockerImageInvalid},
		{"bad reference", []byte(`{"reference":"../evil"}`), protocol.CodeDockerImageInvalid},
		{"password without user", []byte(`{"reference":"registry.example.com/app:1","password":"x"}`),
			protocol.CodeDockerRequestInvalid},
		{"control in password", []byte(`{"reference":"registry.example.com/app:1","username":"u","password":"a\nb"}`),
			protocol.CodeDockerRequestInvalid},
		{"unknown field", []byte(`{"reference":"registry.example.com/app:1","force":true}`),
			protocol.CodeDockerRequestInvalid},
		{"broken json", []byte(`{`), protocol.CodeDockerRequestInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantAPIError(t, apiWriteBody(t, s, http.MethodPost, apiPathImagesPush,
				apiTestToken, tc.body, nil), http.StatusUnprocessableEntity, tc.code)
		})
	}
	if len(mgr.calls) != 0 {
		t.Fatalf("invalid requests reached the backend: %+v", mgr.calls)
	}
}

func TestAPIDockerPushRouting(t *testing.T) {
	s := newDockerObjectServer(t, &dockerPushRouteManager{})
	cases := []struct {
		method, path, allow string
	}{
		{http.MethodGet, apiPathImagesPush, http.MethodPost},
		{http.MethodPut, apiPathImagesPush, http.MethodPost},
		{http.MethodPost, apiPathImagesPushStatus, http.MethodGet},
		{http.MethodPut, apiPathImagesPushStatus, http.MethodGet},
		{http.MethodGet, apiPathImagesPushCancel, http.MethodPost},
		{http.MethodDelete, apiPathImagesPushCancel, http.MethodPost},
		{http.MethodGet, apiPathImagesPush + "/extra", http.MethodDelete},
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
	wantAPIError(t, apiDo(t, s, http.MethodPost, apiPathImagesPush, "", ""),
		http.StatusUnauthorized, "unauthenticated")
}

func TestAPIDockerPushUnavailable(t *testing.T) {
	s := newDockerObjectServer(t, nil)
	body := jsonBytes(t, map[string]string{"reference": "registry.example.com/app:1"})
	for _, tc := range []struct {
		method, path string
		body         []byte
	}{
		{http.MethodPost, apiPathImagesPush, body},
		{http.MethodGet, apiPathImagesPushStatus, nil},
		{http.MethodPost, apiPathImagesPushCancel, nil},
	} {
		wantAPIError(t, apiWriteBody(t, s, tc.method, tc.path, apiTestToken, tc.body, nil),
			http.StatusServiceUnavailable, protocol.CodeDockerUnavailable)
	}
}

func TestAPIDockerPushRedaction(t *testing.T) {
	const secret = "s3cr3t-push-password"
	mgr := &dockerPushRouteManager{
		startProgress: protocol.DockerPushProgress{
			Reference: "registry.example.com/team/app:1.0", Running: true,
			Error:  `registry refused password s3cr3t-push-password`,
			Status: `password=s3cr3t-push-password`,
		},
		statusProgress: protocol.DockerPushProgress{
			Reference: "registry.example.com/team/app:1.0",
			Error:     "token expired: token=abc123",
		},
	}
	s := newDockerObjectServer(t, mgr)
	body := jsonBytes(t, map[string]string{
		"reference": "registry.example.com/team/app:1.0",
		"username":  "alice",
		"password":  secret,
	})
	rec := apiWriteBody(t, s, http.MethodPost, apiPathImagesPush, apiTestToken, body, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("start status = %d (%s)", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("202 payload leaks the password: %s", rec.Body)
	}
	out := dataAs[protocol.DockerPushProgress](t, envelopeOf(t, rec))
	if strings.Contains(out.Error, secret) || strings.Contains(out.Status, secret) ||
		!strings.Contains(out.Error, "***") || !strings.Contains(out.Status, "***") {
		t.Fatalf("sanitised progress = %+v", out)
	}

	// A failure at start is redacted before writeDockerError formats it.
	mgr.startErr = errors.New(`basic auth failed: URL https://alice:` + secret + `@registry.example.com ` +
		`password=` + secret)
	mgr.calls = nil
	rec = apiWriteBody(t, s, http.MethodPost, apiPathImagesPush, apiTestToken, body, nil)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("failed start status = %d (%s)", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("error response leaks the password: %s", rec.Body)
	}
	errBody := envelopeOf(t, rec)
	if errBody.Error == nil || !strings.Contains(errBody.Error.Message, "***") {
		t.Fatalf("redacted error = %+v", errBody.Error)
	}

	// Status has no submitted password; the credential-shaped value in the
	// polled error is still redacted.
	rec = apiGet(t, s, apiPathImagesPushStatus, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "abc123") {
		t.Fatalf("status response leaks the token: %s", rec.Body)
	}
}

func newPushApproval(t *testing.T) (*approvalFixture, *dockerPushRouteManager, []byte) {
	t.Helper()
	fx := newApprovalFixture(t)
	mgr := &dockerPushRouteManager{
		startProgress: protocol.DockerPushProgress{
			Reference: "registry.example.com/team/app:1.0", Running: true,
		},
		statusProgress: protocol.DockerPushProgress{
			Reference: "registry.example.com/team/app:1.0", Running: true, Percent: 10,
		},
		cancelProgress: protocol.DockerPushProgress{
			Reference: "registry.example.com/team/app:1.0", Canceled: true,
		},
	}
	fx.s.docker = mgr
	body := jsonBytes(t, map[string]string{
		"reference": "registry.example.com/team/app:1.0",
		"username":  "alice",
		"password":  "s3cr3t-push-password",
	})
	return fx, mgr, body
}

func TestAPIDockerPushApproval(t *testing.T) {
	if toolRisk(apiToolDockerImagePush) != apiApprovalRiskWrite ||
		toolRisk(apiToolDockerImagePushCancel) != apiApprovalRiskWrite {
		t.Fatal("docker.image.push and docker.image.push.cancel must be write")
	}
	if writeToolMethod[apiToolDockerImagePush] != http.MethodPost ||
		writeToolMethod[apiToolDockerImagePushCancel] != http.MethodPost {
		t.Fatal("push write methods are registered wrong")
	}

	fx, mgr, body := newPushApproval(t)
	startToken := fx.mint(t, apiToolDockerImagePush, http.MethodPost, apiPathImagesPush, body, nil)
	if rec := fx.do(t, http.MethodPost, apiPathImagesPush, body, startToken); rec.Code != http.StatusAccepted {
		t.Fatalf("approved start: status = %d (%s)", rec.Code, rec.Body)
	}
	if call := pushCall(t, mgr, 1); call.Action != protocol.DockerActionImagePush ||
		call.Reference != "registry.example.com/team/app:1.0" ||
		call.Username != "alice" || call.Password != "s3cr3t-push-password" {
		t.Fatalf("approved start request = %+v", call)
	}

	// Status is a read: no token, no consumed row.
	if rec := fx.do(t, http.MethodGet, apiPathImagesPushStatus, nil, ""); rec.Code != http.StatusOK {
		t.Fatalf("status: code = %d (%s)", rec.Code, rec.Body)
	}
	if call := pushCall(t, mgr, 2); call.Action != protocol.DockerActionPushStatus {
		t.Fatalf("status request = %+v", call)
	}

	cancelToken := fx.mint(t, apiToolDockerImagePushCancel, http.MethodPost,
		apiPathImagesPushCancel, nil, nil)
	if rec := fx.do(t, http.MethodPost, apiPathImagesPushCancel, nil, cancelToken); rec.Code != http.StatusOK {
		t.Fatalf("approved cancel: status = %d (%s)", rec.Code, rec.Body)
	}
	if call := pushCall(t, mgr, 3); call.Action != protocol.DockerActionPushCancel {
		t.Fatalf("approved cancel request = %+v", call)
	}
	if n := fx.consumedCount(t); n != 2 {
		t.Fatalf("consumed rows = %d, want start and cancel", n)
	}
}

func TestAPIDockerPushApprovalRejects(t *testing.T) {
	fx, mgr, body := newPushApproval(t)

	// Missing, wrong-tool and wrong-body tokens never reach the backend.
	wantAPIError(t, fx.do(t, http.MethodPost, apiPathImagesPush, body, ""),
		http.StatusForbidden, codeApprovalRequired)
	otherTool := fx.mint(t, apiToolDockerImagePull, http.MethodPost, apiPathImagesPush, body, nil)
	wantAPIError(t, fx.do(t, http.MethodPost, apiPathImagesPush, body, otherTool),
		http.StatusForbidden, codeApprovalToolMismatch)
	wrongBody := jsonBytes(t, map[string]string{
		"reference": "registry.example.com/team/app:1.0",
		"username":  "alice",
		"password":  "other-password",
	})
	wrongBodyToken := fx.mint(t, apiToolDockerImagePush, http.MethodPost, apiPathImagesPush,
		wrongBody, nil)
	wantAPIError(t, fx.do(t, http.MethodPost, apiPathImagesPush, body, wrongBodyToken),
		http.StatusForbidden, codeApprovalArgsMismatch)
	wantAPIError(t, fx.do(t, http.MethodPost, apiPathImagesPushCancel, nil, ""),
		http.StatusForbidden, codeApprovalRequired)
	if len(mgr.calls) != 0 {
		t.Fatalf("rejected approvals reached the backend: %+v", mgr.calls)
	}
}
