package docker

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"saopanel/internal/core/approval"
	"saopanel/pkg/protocol"
)

type fakeDockerAgent struct {
	mu       sync.Mutex
	requests []protocol.DockerManageRequest
	reply    func(protocol.DockerManageRequest) (any, error)
	err      error
}

func (f *fakeDockerAgent) Call(_ context.Context, name string, raw json.RawMessage) (string, json.RawMessage, error) {
	if name != protocol.DockerTool {
		return "", nil, errors.New("unexpected tool " + name)
	}
	var req protocol.DockerManageRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return "", nil, err
	}
	f.mu.Lock()
	f.requests = append(f.requests, req)
	f.mu.Unlock()
	if f.err != nil {
		return "node-1", nil, f.err
	}
	value, err := f.reply(req)
	if err != nil {
		return "node-1", nil, err
	}
	out, err := json.Marshal(value)
	return "node-1", out, err
}

func (f *fakeDockerAgent) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func (f *fakeDockerAgent) last() protocol.DockerManageRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) == 0 {
		return protocol.DockerManageRequest{}
	}
	return f.requests[len(f.requests)-1]
}

func dockerRequest(method, path, body string, admin bool) *http.Request {
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	if admin {
		ctx := approval.WithRole(req.Context(), "admin")
		ctx = approval.WithActor(ctx, "alice")
		req = req.WithContext(ctx)
	}
	return req
}

func serveDocker(t *testing.T, m *Module, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, req)
	return rec
}

func enabledModule(agent *fakeDockerAgent, allowed ...string) *Module {
	m := New(Deps{Enabled: true, AllowedContainers: allowed})
	if agent != nil {
		m.SetAgent(agent)
	}
	return m
}

func TestDockerHTTPRequiresAdmin(t *testing.T) {
	m := enabledModule(&fakeDockerAgent{}, "web")
	cases := []struct{ method, path string }{
		{http.MethodGet, "/status"},
		{http.MethodGet, "/containers"},
		{http.MethodGet, "/containers/web"},
		{http.MethodPost, "/containers/web/start"},
		{http.MethodGet, "/containers/web/logs"},
		{http.MethodGet, "/images"},
		{http.MethodGet, "/compose"},
	}
	for _, tc := range cases {
		rec := serveDocker(t, m, dockerRequest(tc.method, tc.path, "", false))
		if rec.Code != http.StatusForbidden ||
			!strings.Contains(rec.Body.String(), protocol.CodeDockerAdminRequired) {
			t.Fatalf("%s %s = %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestDockerDisabledStatusAndRoutes(t *testing.T) {
	m := New(Deps{})
	rec := serveDocker(t, m, dockerRequest(http.MethodGet, "/status", "", true))
	if rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"enabled":false`) ||
		!strings.Contains(rec.Body.String(), protocol.CodeDockerDisabled) {
		t.Fatalf("disabled status = %d %s", rec.Code, rec.Body.String())
	}
	for _, path := range []string{
		"/containers", "/containers?all=bad", "/containers/web",
		"/images", "/images?limit=-1", "/compose", "/networks", "/networks?state=running",
	} {
		rec = serveDocker(t, m, dockerRequest(http.MethodGet, path, "", true))
		if rec.Code != http.StatusServiceUnavailable ||
			!strings.Contains(rec.Body.String(), protocol.CodeDockerDisabled) {
			t.Fatalf("disabled %s = %d %s", path, rec.Code, rec.Body.String())
		}
	}
	rec = serveDocker(t, m, dockerRequest(http.MethodPost, "/images/pull", `{bad`, true))
	if rec.Code != http.StatusServiceUnavailable ||
		!strings.Contains(rec.Body.String(), protocol.CodeDockerDisabled) {
		t.Fatalf("disabled pull = %d %s", rec.Code, rec.Body.String())
	}
	rec = serveDocker(t, m, dockerRequest(http.MethodPost, "/containers/web/start", "", true))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("disabled start = %d %s", rec.Code, rec.Body.String())
	}
	if m.Tools() != nil {
		t.Fatal("disabled module must publish no tools")
	}
}

func TestDockerStatusWithNoAgent(t *testing.T) {
	m := enabledModule(nil)
	rec := serveDocker(t, m, dockerRequest(http.MethodGet, "/status", "", true))
	if rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"enabled":true`) ||
		!strings.Contains(rec.Body.String(), `"available":false`) ||
		!strings.Contains(rec.Body.String(), protocol.CodeDockerUnavailable) {
		t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
	}
	rec = serveDocker(t, m, dockerRequest(http.MethodGet, "/containers", "", true))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("containers = %d %s", rec.Code, rec.Body.String())
	}
}

func TestDockerHTTPReadRoutes(t *testing.T) {
	agent := &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		switch req.Action {
		case protocol.DockerActionStatus:
			return protocol.DockerRuntimeStatus{
				Version: "27.0.0", APIVersion: "1.45", ContainersTotal: 3,
				ContainersRunning: 1, Images: 2, ComposeProjects: 1,
				Socket: "/run/agent.sock",
			}, nil
		case protocol.DockerActionPS:
			return protocol.DockerContainerList{Containers: []protocol.DockerContainer{{
				ID: "a", Name: "web", State: "running",
			}}, Count: 1}, nil
		case protocol.DockerActionInspect:
			return protocol.DockerContainerDetail{DockerContainer: protocol.DockerContainer{
				ID: "a", Name: "web", State: "running",
			}}, nil
		case protocol.DockerActionLogs:
			return protocol.DockerLogs{Container: "a", Logs: "ok", Bytes: 2}, nil
		case protocol.DockerActionStats:
			return protocol.DockerStats{ContainerID: "a", CPUPercent: 1.5}, nil
		case protocol.DockerActionImages:
			return protocol.DockerImageList{Count: 1}, nil
		case protocol.DockerActionNetworks:
			return protocol.DockerNetworkList{Count: 1}, nil
		case protocol.DockerActionCompose:
			return protocol.DockerComposeList{Count: 1}, nil
		default:
			return map[string]any{}, nil
		}
	}}
	m := enabledModule(agent, "web")
	assertDockerReadRoutes(t, m, agent)
}

func assertDockerReadRoutes(t *testing.T, m *Module, agent *fakeDockerAgent) {
	t.Helper()
	rec := serveDocker(t, m, dockerRequest(http.MethodGet, "/status", "", true))
	if rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"containers_total":3`) ||
		!strings.Contains(rec.Body.String(), `"node_id":"node-1"`) ||
		!strings.Contains(rec.Body.String(), `"socket":"/run/agent.sock"`) {
		t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
	}
	rec = serveDocker(t, m, dockerRequest(http.MethodGet, "/containers?all=1", "", true))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"web"`) {
		t.Fatalf("containers = %d %s", rec.Code, rec.Body.String())
	}
	if !agent.last().All {
		t.Fatal("all=1 did not reach the agent")
	}
	for _, tc := range []struct{ path, want string }{
		{"/containers/a", "web"},
		{"/containers/a/logs?tail=12", "ok"},
		{"/containers/a/stats", "cpu_percent"},
		{"/images", "images"},
		{"/networks", "networks"},
		{"/compose", "projects"},
	} {
		rec = serveDocker(t, m, dockerRequest(http.MethodGet, tc.path, "", true))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("%s = %d %s", tc.path, rec.Code, rec.Body.String())
		}
	}
	if rec = serveDocker(t, m, dockerRequest(http.MethodGet, "/containers?all=nope", "", true)); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad bool = %d %s", rec.Code, rec.Body.String())
	}
}

func TestDockerWritesUseAllowlistAndTypedConfirm(t *testing.T) {
	agent := &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		switch req.Action {
		case protocol.DockerActionInspect:
			name := "web"
			if req.ID == "db" {
				name = "db"
			}
			return protocol.DockerContainerDetail{DockerContainer: protocol.DockerContainer{
				ID: "id-" + req.ID, Name: name, State: "running",
			}}, nil
		case protocol.DockerActionStart:
			return protocol.DockerContainerAction{ID: req.ID, Action: req.Action}, nil
		case protocol.DockerActionRemove:
			return protocol.DockerRemoveResult{ID: req.ID, Name: req.Confirm, Removed: true}, nil
		default:
			return map[string]any{}, nil
		}
	}}
	m := enabledModule(agent, "web")
	rec := serveDocker(t, m, dockerRequest(http.MethodPost, "/containers/web/start", "", true))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"web"`) {
		t.Fatalf("allowed start = %d %s", rec.Code, rec.Body.String())
	}
	if agent.last().Action != protocol.DockerActionStart || agent.last().ID != "id-web" {
		t.Fatalf("start request = %+v", agent.last())
	}
	rec = serveDocker(t, m, dockerRequest(http.MethodPost, "/containers/db/start", "", true))
	if rec.Code != http.StatusForbidden ||
		!strings.Contains(rec.Body.String(), protocol.CodeDockerNotAllowed) {
		t.Fatalf("denied start = %d %s", rec.Code, rec.Body.String())
	}
	before := len(agent.requests)
	rec = serveDocker(t, m, dockerRequest(http.MethodDelete, "/containers/web?confirm=wrong", "", true))
	if rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Body.String(), protocol.CodeDockerConfirmInvalid) {
		t.Fatalf("wrong remove confirm = %d %s requests=%d", rec.Code, rec.Body.String(), len(agent.requests))
	}
	for _, req := range agent.requests[before:] {
		if req.Action == protocol.DockerActionRemove {
			t.Fatalf("wrong confirm reached remove: %+v", req)
		}
	}
	rec = serveDocker(t, m, dockerRequest(http.MethodDelete, "/containers/web?confirm=web", "", true))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"removed":true`) {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body.String())
	}
}

func TestDockerImagesPullAndPruneRoutes(t *testing.T) {
	agent := &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		switch req.Action {
		case protocol.DockerActionPull:
			return protocol.DockerPullResult{Reference: req.Reference, Status: "Downloaded"}, nil
		case protocol.DockerActionPrune:
			return protocol.DockerPruneResult{SpaceReclaimed: 10}, nil
		case protocol.DockerActionImageRemove:
			return protocol.DockerImageRemoveResult{Reference: req.Reference, Deleted: []string{req.Reference}}, nil
		default:
			return map[string]any{}, nil
		}
	}}
	m := enabledModule(agent)
	rec := serveDocker(t, m, dockerRequest(http.MethodPost, "/images/pull",
		`{"reference":"alpine:3.20"}`, true))
	if rec.Code != http.StatusOK || agent.last().Reference != "alpine:3.20" {
		t.Fatalf("pull = %d %s req=%+v", rec.Code, rec.Body.String(), agent.last())
	}
	rec = serveDocker(t, m, dockerRequest(http.MethodPost, "/images/prune?confirm=PRUNE", "", true))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"space_reclaimed":10`) {
		t.Fatalf("prune = %d %s", rec.Code, rec.Body.String())
	}
	if agent.last().Confirm != "PRUNE" {
		t.Fatalf("prune request = %+v", agent.last())
	}
	rec = serveDocker(t, m, dockerRequest(http.MethodDelete,
		"/images/alpine:3.20?confirm=alpine:3.20", "", true))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"reference":"alpine:3.20"`) {
		t.Fatalf("image remove = %d %s", rec.Code, rec.Body.String())
	}
}

func TestDockerImageRouteAcceptsEncodedRepository(t *testing.T) {
	agent := &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		return protocol.DockerImageRemoveResult{Reference: req.Reference}, nil
	}}
	m := enabledModule(agent)
	rec := serveDocker(t, m, dockerRequest(http.MethodDelete,
		"/images/registry.example.com%2Fteam%2Fapp:1.0?confirm=registry.example.com%2Fteam%2Fapp:1.0",
		"", true))
	if rec.Code != http.StatusOK {
		t.Fatalf("encoded image = %d %s", rec.Code, rec.Body.String())
	}
	if agent.last().Reference != "registry.example.com/team/app:1.0" {
		t.Fatalf("reference = %q", agent.last().Reference)
	}
}

func TestDockerComposeWriteAllowlistAndConfirm(t *testing.T) {
	agent := &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		switch req.Action {
		case protocol.DockerActionCompose:
			return protocol.DockerComposeList{Projects: []protocol.DockerComposeProject{{
				Name: "demo",
				Containers: []protocol.DockerComposeContainer{
					{ID: "a", Name: "demo-web-1", State: "exited"},
					{ID: "b", Name: "demo-db-1", State: "running"},
				},
			}}, Count: 1}, nil
		case protocol.DockerActionComposeUp:
			return protocol.DockerComposeResult{Project: "demo", Action: req.Action,
				Started: []string{"demo-web-1"}}, nil
		default:
			return map[string]any{}, nil
		}
	}}
	m := enabledModule(agent, "demo-web-*")
	rec := serveDocker(t, m, dockerRequest(http.MethodPost, "/compose/demo/up?confirm=demo", "", true))
	if rec.Code != http.StatusForbidden ||
		!strings.Contains(rec.Body.String(), protocol.CodeDockerNotAllowed) {
		t.Fatalf("partial allowlist = %d %s", rec.Code, rec.Body.String())
	}
	m = enabledModule(agent, "demo-*")
	before := len(agent.requests)
	rec = serveDocker(t, m, dockerRequest(http.MethodPost, "/compose/demo/up?confirm=no", "", true))
	if rec.Code != http.StatusUnprocessableEntity || len(agent.requests) != before {
		t.Fatalf("wrong compose confirm = %d %s", rec.Code, rec.Body.String())
	}
	rec = serveDocker(t, m, dockerRequest(http.MethodPost, "/compose/demo/up?confirm=demo", "", true))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"demo-web-1"`) {
		t.Fatalf("compose up = %d %s", rec.Code, rec.Body.String())
	}
}

func TestDockerErrorMapping(t *testing.T) {
	cases := map[string]int{
		protocol.CodeDockerUnavailable:       http.StatusServiceUnavailable,
		protocol.CodeDockerNotAllowed:        http.StatusForbidden,
		protocol.CodeDockerConfirmInvalid:    http.StatusUnprocessableEntity,
		protocol.CodeDockerContainerNotFound: http.StatusNotFound,
		protocol.CodeDockerTimeout:           http.StatusGatewayTimeout,
		protocol.CodeDockerError:             http.StatusBadGateway,
	}
	for code, want := range cases {
		m := enabledModule(&fakeDockerAgent{err: &codedDockerError{code: code}})
		rec := serveDocker(t, m, dockerRequest(http.MethodGet, "/images", "", true))
		if rec.Code != want || !strings.Contains(rec.Body.String(), code) {
			t.Fatalf("%s = %d %s", code, rec.Code, rec.Body.String())
		}
	}
}

type codedDockerError struct{ code string }

func (e *codedDockerError) Error() string { return "coded" }
func (e *codedDockerError) Code() string  { return e.code }
