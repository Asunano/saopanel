package docker

import (
	"net/http"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func storageAgent() *fakeDockerAgent {
	return &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		switch req.Action {
		case protocol.DockerActionVolumes:
			return protocol.DockerVolumeList{
				Volumes: []protocol.DockerVolume{{Name: "app-data", Driver: "local"}},
				Count:   1, Total: 1,
			}, nil
		case protocol.DockerActionVolumeCreate:
			return protocol.DockerVolume{Name: req.Name, Driver: "local"}, nil
		case protocol.DockerActionVolumeRemove:
			return protocol.DockerVolumeRemoveResult{Name: req.ID, Removed: true}, nil
		case protocol.DockerActionNetworkCreate:
			return protocol.DockerNetworkCreateResult{ID: "net-1", Name: req.Name, Driver: "bridge"}, nil
		case protocol.DockerActionNetworkRemove:
			return protocol.DockerNetworkRemoveResult{ID: req.ID, Name: "front", Removed: true}, nil
		default:
			return nil, nil
		}
	}}
}

func TestDockerVolumeRoutes(t *testing.T) {
	agent := storageAgent()
	m := enabledModule(agent, "web")

	rec := serveDocker(t, m, dockerRequest(http.MethodGet, "/volumes?q=app", "", true))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"app-data"`) {
		t.Fatalf("list = %d %s", rec.Code, rec.Body.String())
	}

	rec = serveDocker(t, m, dockerRequest(http.MethodPost, "/volumes", `{"name":"app-data"}`, true))
	if rec.Code != http.StatusOK || agent.last().Action != protocol.DockerActionVolumeCreate ||
		agent.last().Name != "app-data" {
		t.Fatalf("create = %d %s req=%+v", rec.Code, rec.Body.String(), agent.last())
	}

	rec = serveDocker(t, m, dockerRequest(http.MethodDelete,
		"/volumes/app-data?confirm=app-data&force=1", "", true))
	if rec.Code != http.StatusOK || agent.last().Action != protocol.DockerActionVolumeRemove ||
		agent.last().ID != "app-data" || !agent.last().Force {
		t.Fatalf("remove = %d %s req=%+v", rec.Code, rec.Body.String(), agent.last())
	}
}

func TestDockerNetworkRoutes(t *testing.T) {
	agent := storageAgent()
	m := enabledModule(agent, "web")

	rec := serveDocker(t, m, dockerRequest(http.MethodPost, "/networks",
		`{"name":"front","driver":"bridge"}`, true))
	if rec.Code != http.StatusOK || agent.last().Action != protocol.DockerActionNetworkCreate ||
		agent.last().Driver != "bridge" {
		t.Fatalf("create = %d %s req=%+v", rec.Code, rec.Body.String(), agent.last())
	}

	rec = serveDocker(t, m, dockerRequest(http.MethodDelete, "/networks/net-1?confirm=front", "", true))
	if rec.Code != http.StatusOK || agent.last().Action != protocol.DockerActionNetworkRemove ||
		agent.last().ID != "net-1" {
		t.Fatalf("remove = %d %s req=%+v", rec.Code, rec.Body.String(), agent.last())
	}
}

func TestDockerStorageRoutesNeedEnabled(t *testing.T) {
	m := New(Deps{})
	m.SetAgent(storageAgent())
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/volumes"},
		{http.MethodPost, "/volumes"},
		{http.MethodPost, "/networks"},
		{http.MethodDelete, "/networks/x"},
	} {
		rec := serveDocker(t, m, dockerRequest(tc.method, tc.path, `{"name":"x"}`, true))
		if rec.Code != http.StatusServiceUnavailable ||
			!strings.Contains(rec.Body.String(), protocol.CodeDockerDisabled) {
			t.Fatalf("%s %s = %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}
