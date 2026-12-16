package agentcore

// P4a-7 route tests: the fake dockerManager proves what the HTTP layer passes
// on, while the handler's own code decides validation and response shape. The
// real-token approval tests live in api_docker_approval_test.go.

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// apiDockerManager is the fixture backend: it records every request and
// returns one configured value or error. Removal repeats the backend's own
// confirm check so a mismatched confirmation fails like dockerctl does.
type apiDockerManager struct {
	calls []protocol.DockerManageRequest
	data  any
	err   error
}

func (f *apiDockerManager) Do(_ context.Context, req protocol.DockerManageRequest) (any, error) {
	f.calls = append(f.calls, req)
	if f.err != nil {
		return nil, f.err
	}
	if req.Action == protocol.DockerActionRemove && req.Confirm != req.ID {
		return nil, dockerctl.Coded(protocol.CodeDockerConfirmInvalid, "请准确输入容器名称确认删除")
	}
	return f.data, nil
}

func newDockerHTTPTestServer(t *testing.T, mgr dockerManager) *APIServer {
	t.Helper()
	s, _ := newTestAPIServer(t, APIOptions{})
	s.docker = mgr
	return s
}

func dockerCall(t *testing.T, mgr *apiDockerManager) protocol.DockerManageRequest {
	t.Helper()
	if len(mgr.calls) == 0 {
		t.Fatal("manager was not called")
	}
	return mgr.calls[len(mgr.calls)-1]
}

func TestAPIDockerStatus(t *testing.T) {
	mgr := &apiDockerManager{data: protocol.DockerRuntimeStatus{
		Version: "27.1.1", APIVersion: "1.46", ContainersTotal: 4,
		ContainersRunning: 3, Images: 9, ComposeProjects: 2, Socket: "/var/run/docker.sock",
	}}
	s := newDockerHTTPTestServer(t, mgr)
	rec := apiGet(t, s, apiPathDockerStatus, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[protocol.DockerRuntimeStatus](t, envelopeOf(t, rec))
	if out.Version != "27.1.1" || out.ContainersTotal != 4 || out.ContainersRunning != 3 ||
		out.Images != 9 || out.ComposeProjects != 2 {
		t.Fatalf("status payload = %+v", out)
	}
	if call := dockerCall(t, mgr); call.Action != protocol.DockerActionStatus {
		t.Fatalf("action = %q", call.Action)
	}
}

func TestAPIDockerContainerList(t *testing.T) {
	mgr := &apiDockerManager{data: protocol.DockerContainerList{
		Containers: []protocol.DockerContainer{{ID: "c1", Name: "web", State: "running"}},
		Count:      1, Total: 3, Limit: 2, Offset: 1, HasMore: true,
	}}
	s := newDockerHTTPTestServer(t, mgr)
	rec := apiGet(t, s, apiPathContainers, url.Values{
		"all": {"1"}, "query": {"web"}, "state": {"running"},
		"limit": {"2"}, "offset": {"1"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	call := dockerCall(t, mgr)
	if call.Action != protocol.DockerActionPS || !call.All || call.Query != "web" ||
		call.State != "running" || call.Limit != 2 || call.Offset != 1 || call.ID != "" {
		t.Fatalf("request = %+v", call)
	}
	out := dataAs[protocol.DockerContainerList](t, envelopeOf(t, rec))
	if out.Count != 1 || out.Total != 3 || !out.HasMore || out.Containers[0].Name != "web" {
		t.Fatalf("list payload = %+v", out)
	}

	wantAPIError(t, apiGet(t, s, apiPathContainers, url.Values{"all": {"maybe"}}),
		http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	wantAPIError(t, apiGet(t, s, apiPathContainers, url.Values{"limit": {"abc"}}),
		http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	wantAPIError(t, apiGet(t, s, apiPathContainers, url.Values{"state": {"bogus"}}),
		http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
}

func TestAPIDockerInspectLogsStats(t *testing.T) {
	mgr := &apiDockerManager{}
	s := newDockerHTTPTestServer(t, mgr)

	mgr.data = protocol.DockerContainerDetail{DockerContainer: protocol.DockerContainer{
		ID: "c1", Name: "web", State: "running",
	}}
	rec := apiGet(t, s, apiPathContainers+"/web", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("inspect status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.Action != protocol.DockerActionInspect || call.ID != "web" {
		t.Fatalf("inspect request = %+v", call)
	}
	if out := dataAs[protocol.DockerContainerDetail](t, envelopeOf(t, rec)); out.ID != "c1" {
		t.Fatalf("inspect payload = %+v", out)
	}

	mgr.calls = nil
	mgr.data = protocol.DockerLogs{Container: "web", Logs: "line\n", Bytes: 5, Truncated: true}
	rec = apiGet(t, s, apiPathContainers+"/web/logs", url.Values{"tail": {"25"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("logs status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.Action != protocol.DockerActionLogs ||
		call.ID != "web" || call.Tail != 25 {
		t.Fatalf("logs request = %+v", call)
	}
	if out := dataAs[protocol.DockerLogs](t, envelopeOf(t, rec)); !out.Truncated || out.Bytes != 5 {
		t.Fatalf("logs payload = %+v", out)
	}
	wantAPIError(t, apiGet(t, s, apiPathContainers+"/web/logs", url.Values{"tail": {"abc"}}),
		http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	wantAPIError(t, apiGet(t, s, apiPathContainers+"/web/logs", url.Values{"tail": {"99999"}}),
		http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)

	mgr.calls = nil
	mgr.data = protocol.DockerStats{ContainerID: "c1", CPUPercent: 1.5, PIDs: 2}
	rec = apiGet(t, s, apiPathContainers+"/web/stats", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("stats status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.Action != protocol.DockerActionStats || call.ID != "web" {
		t.Fatalf("stats request = %+v", call)
	}
	if out := dataAs[protocol.DockerStats](t, envelopeOf(t, rec)); out.PIDs != 2 || out.CPUPercent != 1.5 {
		t.Fatalf("stats payload = %+v", out)
	}
}

func TestAPIDockerLifecycle(t *testing.T) {
	for _, action := range []string{"start", "stop", "restart"} {
		t.Run(action, func(t *testing.T) {
			mgr := &apiDockerManager{data: protocol.DockerContainerAction{
				ID: "web", Name: "web", Action: action,
			}}
			s := newDockerHTTPTestServer(t, mgr)
			rec := apiDo(t, s, http.MethodPost, apiPathContainers+"/web/"+action,
				apiTestToken, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
			}
			if call := dockerCall(t, mgr); call.Action != action || call.ID != "web" ||
				call.Name != "" || call.Tail != 0 {
				t.Fatalf("request = %+v", call)
			}
			if out := dataAs[protocol.DockerContainerAction](t, envelopeOf(t, rec)); out.Action != action {
				t.Fatalf("payload = %+v", out)
			}
			wantAPIError(t, apiGet(t, s, apiPathContainers+"/web/"+action, nil),
				http.StatusMethodNotAllowed, "method_not_allowed")
		})
	}
}

func TestAPIDockerRename(t *testing.T) {
	mgr := &apiDockerManager{data: protocol.DockerRenameResult{ID: "web", From: "web", To: "web-2"}}
	s := newDockerHTTPTestServer(t, mgr)
	target := apiPathContainers + "/web/rename"
	rec := apiWriteBody(t, s, http.MethodPost, target, apiTestToken,
		jsonBytes(t, map[string]string{"name": "web-2"}), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.Action != "rename" || call.ID != "web" || call.Name != "web-2" {
		t.Fatalf("request = %+v", call)
	}
	if out := dataAs[protocol.DockerRenameResult](t, envelopeOf(t, rec)); out.To != "web-2" {
		t.Fatalf("payload = %+v", out)
	}

	mgr.calls = nil
	wantAPIError(t, apiWriteBody(t, s, http.MethodPost, target, apiTestToken,
		jsonBytes(t, map[string]string{}), nil),
		http.StatusUnprocessableEntity, protocol.CodeDockerContainerInvalid)
	wantAPIError(t, apiWriteBody(t, s, http.MethodPost, target, apiTestToken,
		[]byte(`{"name":"web-2","extra":1}`), nil),
		http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	wantAPIError(t, apiWriteBody(t, s, http.MethodPost, target, apiTestToken,
		[]byte("{"), nil), http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	wantAPIError(t, apiGet(t, s, target, nil), http.StatusMethodNotAllowed, "method_not_allowed")
}

func TestAPIDockerRemoveConfirm(t *testing.T) {
	mgr := &apiDockerManager{data: protocol.DockerRemoveResult{
		ID: "web", Name: "web", Removed: true,
	}}
	s := newDockerHTTPTestServer(t, mgr)
	target := apiPathContainers + "/web?confirm=web&force=1"
	rec := apiDo(t, s, http.MethodDelete, target, apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.Action != protocol.DockerActionRemove ||
		call.ID != "web" || call.Confirm != "web" || !call.Force || call.RemoveVolumes {
		t.Fatalf("request = %+v", call)
	}
	if out := dataAs[protocol.DockerRemoveResult](t, envelopeOf(t, rec)); !out.Removed {
		t.Fatalf("payload = %+v", out)
	}

	wantAPIError(t, apiDo(t, s, http.MethodDelete, apiPathContainers+"/web",
		apiTestToken, ""), http.StatusUnprocessableEntity, protocol.CodeDockerConfirmInvalid)
	wantAPIError(t, apiDo(t, s, http.MethodDelete,
		apiPathContainers+"/web?confirm=other", apiTestToken, ""),
		http.StatusUnprocessableEntity, protocol.CodeDockerConfirmInvalid)
	wantAPIError(t, apiDo(t, s, http.MethodDelete,
		apiPathContainers+"/web?confirm=web&force=maybe", apiTestToken, ""),
		http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	// remove_volumes is forwarded as the Engine's ?v=1 (P9-3), not refused.
	rec = apiDo(t, s, http.MethodDelete,
		apiPathContainers+"/web?confirm=web&remove_volumes=1", apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("remove with volumes: status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); !call.RemoveVolumes {
		t.Fatalf("remove_volumes not forwarded: %+v", call)
	}
}

func TestAPIDockerRoutingAndAuth(t *testing.T) {
	s := newDockerHTTPTestServer(t, &apiDockerManager{})
	wantAPIError(t, apiDo(t, s, http.MethodGet, apiPathDockerStatus, "", ""),
		http.StatusUnauthorized, "unauthenticated")
	for _, tc := range []struct{ method, path, allow string }{
		{http.MethodPost, apiPathDockerStatus, http.MethodGet},
		{http.MethodPut, apiPathContainers, "GET, HEAD, POST"},
		{http.MethodPut, apiPathContainers + "/web", "GET, HEAD, DELETE"},
		{http.MethodPost, apiPathContainers + "/web/logs", http.MethodGet},
		{http.MethodDelete, apiPathContainers + "/web/start", http.MethodPost},
		{http.MethodGet, apiPathContainers + "/web/rename", http.MethodPost},
	} {
		rec := apiDo(t, s, tc.method, tc.path, apiTestToken, "")
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != tc.allow {
			t.Fatalf("%s %s: status = %d, Allow = %q", tc.method, tc.path,
				rec.Code, rec.Header().Get("Allow"))
		}
	}
	for _, path := range []string{
		"/v1/docker", "/v1/docker/other", apiPathContainers + "/",
		apiPathContainers + "/web/bogus", apiPathContainers + "/web/logs/extra",
	} {
		wantAPIError(t, apiGet(t, s, path, nil), http.StatusNotFound, "not_found")
	}
}

func TestAPIDockerUnavailable(t *testing.T) {
	s := newDockerHTTPTestServer(t, nil)
	targets := []struct{ method, path string }{
		{http.MethodGet, apiPathDockerStatus},
		{http.MethodGet, apiPathContainers},
		{http.MethodGet, apiPathContainers + "/web"},
		{http.MethodGet, apiPathContainers + "/web/logs"},
		{http.MethodGet, apiPathContainers + "/web/stats"},
		{http.MethodPost, apiPathContainers},
		{http.MethodPost, apiPathContainers + "/web/start"},
	}
	for _, tc := range targets {
		wantAPIError(t, apiDo(t, s, tc.method, tc.path, apiTestToken, ""),
			http.StatusServiceUnavailable, protocol.CodeDockerUnavailable)
	}
	wantAPIError(t, apiDo(t, s, http.MethodDelete,
		apiPathContainers+"/web?confirm=web", apiTestToken, ""),
		http.StatusServiceUnavailable, protocol.CodeDockerUnavailable)
}
