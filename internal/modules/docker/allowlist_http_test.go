package docker

import (
	"net/http"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func TestDockerInspectLogsAndStatsUseAllowlist(t *testing.T) {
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
		case protocol.DockerActionLogs:
			return protocol.DockerLogs{Container: req.ID, Logs: "ok"}, nil
		case protocol.DockerActionStats:
			return protocol.DockerStats{ContainerID: req.ID}, nil
		default:
			return map[string]any{}, nil
		}
	}}
	m := enabledModule(agent, "web")
	for _, path := range []string{"/containers/db", "/containers/db/logs", "/containers/db/stats"} {
		rec := serveDocker(t, m, dockerRequest(http.MethodGet, path, "", true))
		if rec.Code != http.StatusForbidden ||
			!strings.Contains(rec.Body.String(), protocol.CodeDockerNotAllowed) {
			t.Fatalf("denied %s = %d %s", path, rec.Code, rec.Body.String())
		}
	}
	for _, path := range []string{"/containers/web", "/containers/web/logs?tail=10", "/containers/web/stats"} {
		rec := serveDocker(t, m, dockerRequest(http.MethodGet, path, "", true))
		if rec.Code != http.StatusOK {
			t.Fatalf("allowed %s = %d %s", path, rec.Code, rec.Body.String())
		}
	}
	if agent.last().ID != "id-web" {
		t.Fatalf("stats/logs should use the resolved id: %+v", agent.last())
	}
}
