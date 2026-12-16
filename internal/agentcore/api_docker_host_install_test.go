package agentcore

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"

	"saopanel/pkg/protocol"
)

func TestAPIDockerHostInstall(t *testing.T) {
	mgr := &apiDockerManager{data: protocol.DockerHostStatus{Installed: false}}
	s := newDockerHTTPTestServer(t, mgr)
	body := []byte(`{"confirm":"install"}`)
	rec := apiWriteBody(t, s, http.MethodPost, apiPathDockerHostInstall, apiTestToken, body, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	// The wire token is the ASCII "install"; the installer core still demands
	// its own phrase, so the handler must translate instead of forwarding the
	// wire value into a rejection.
	call := dockerCall(t, mgr)
	if call.Action != protocol.DockerActionHostInstall || call.Confirm != dockerConfirmToken {
		t.Fatalf("call = %+v", call)
	}
}

func TestAPIDockerHostInstallConfirm(t *testing.T) {
	mgr := &apiDockerManager{}
	s := newDockerHTTPTestServer(t, mgr)
	for _, body := range []string{`{}`, `{"confirm":"no"}`, `{"confirm":"安装 Docker"}`} {
		rec := apiWriteBody(t, s, http.MethodPost, apiPathDockerHostInstall, apiTestToken, []byte(body), nil)
		wantAPIError(t, rec, http.StatusUnprocessableEntity, "args_invalid")
	}
	if len(mgr.calls) != 0 {
		t.Fatalf("confirm failures reached backend: %+v", mgr.calls)
	}
}

// installOnlyManager is agentDocker.Do for the one host-install action: the
// handler's confirm must satisfy the real installer, which is exactly the step
// a fake manager cannot prove.
type installOnlyManager struct{ host *dockerInstaller }

func (m installOnlyManager) Do(_ context.Context, req protocol.DockerManageRequest) (any, error) {
	if req.Action != protocol.DockerActionHostInstall {
		return nil, nil
	}
	return m.host.Start(context.Background(), req.Confirm)
}

// TestAPIDockerHostInstallStartsRealPlan pins the whole v1 chain: the ASCII
// wire confirm reaches the real installer without a 422, the answer is 202 with
// the DockerHostStatus envelope, and the fixed plan actually starts.
func TestAPIDockerHostInstallStartsRealPlan(t *testing.T) {
	host := newDockerInstaller("/run/x.sock")
	host.runner = aptRunner()
	host.euid = func() int { return 0 }
	host.daemonPath = filepath.Join(t.TempDir(), "daemon.json")
	s := newDockerHTTPTestServer(t, installOnlyManager{host: host})
	rec := apiWriteBody(t, s, http.MethodPost, apiPathDockerHostInstall, apiTestToken,
		[]byte(`{"confirm":"install"}`), nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[protocol.DockerHostStatus](t, envelopeOf(t, rec))
	// The fake plan is fast enough to finish before this assertion. Accept
	// either state: still running, or already done with FinishedAt set.
	if out.Install == nil || out.Install.Failed || len(out.Install.Steps) == 0 {
		t.Fatalf("install state = %+v", out.Install)
	}
	if !out.Install.Running && out.Install.FinishedAt == 0 {
		t.Fatalf("finished install has no finished_at: %+v", out.Install)
	}
	// Drain the plan so the background run does not outlive the test.
	status := waitInstall(t, host)
	if status.Install == nil || status.Install.Failed {
		t.Fatalf("plan = %+v", status.Install)
	}
}

// The install body may carry the mirror fields; they reach the manager even
// though the wire confirm is still the ASCII "install".
func TestAPIDockerHostInstallCarriesMirror(t *testing.T) {
	mgr := &apiDockerManager{data: protocol.DockerHostStatus{}}
	s := newDockerHTTPTestServer(t, mgr)
	body := []byte(`{"confirm":"install","registry_mirrors":"https://m.example"}`)
	rec := apiWriteBody(t, s, http.MethodPost, apiPathDockerHostInstall, apiTestToken, body, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	call := dockerCall(t, mgr)
	if call.Confirm != dockerConfirmToken || len(call.RegistryMirrors) != 1 ||
		call.RegistryMirrors[0] != "https://m.example" {
		t.Fatalf("call = %+v", call)
	}
}

// The install body is a closed vocabulary like the other three host routes: a
// misspelled mirror field is a 422, not an install that silently drops it.
func TestAPIDockerHostInstallRejectsUnknownField(t *testing.T) {
	mgr := &apiDockerManager{data: protocol.DockerHostStatus{}}
	s := newDockerHTTPTestServer(t, mgr)
	for _, body := range []string{
		`{"confirm":"install","registry_mirror":["https://mirror.example"]}`,
		`{"confirm":"install","keep_data":false}`,
	} {
		rec := apiWriteBody(t, s, http.MethodPost, apiPathDockerHostInstall, apiTestToken, []byte(body), nil)
		wantAPIError(t, rec, http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	}
	if len(mgr.calls) != 0 {
		t.Fatalf("unknown fields reached backend: %+v", mgr.calls)
	}
}
