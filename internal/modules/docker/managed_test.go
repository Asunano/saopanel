package docker

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func TestManagedContainerLabelIsAnAllowlistSource(t *testing.T) {
	agent := &fakeDockerAgent{}
	agent.reply = func(req protocol.DockerManageRequest) (any, error) {
		switch req.Action {
		case protocol.DockerActionInspect:
			return protocol.DockerContainerDetail{
				DockerContainer: protocol.DockerContainer{
					ID: "abc", Name: "saopanel-demo", Managed: true, AppID: "demo",
				},
			}, nil
		case protocol.DockerActionStart:
			return protocol.DockerContainerAction{ID: "abc", Action: req.Action}, nil
		default:
			return map[string]any{}, nil
		}
	}
	m := enabledModule(agent, "some-other")
	rec := serveDocker(t, m, dockerRequest(http.MethodPost, "/containers/abc/start", "", true))
	if rec.Code != http.StatusOK {
		t.Fatalf("managed start = %d %s", rec.Code, rec.Body.String())
	}
	if agent.last().Action != protocol.DockerActionStart {
		t.Fatalf("last request = %+v", agent.last())
	}
}

func TestUnmanagedLabelAndNameStillDenied(t *testing.T) {
	agent := &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		return protocol.DockerContainerDetail{
			DockerContainer: protocol.DockerContainer{
				ID: "abc", Name: "saopanel-demo", Managed: true, AppID: "",
			},
		}, nil
	}}
	m := enabledModule(agent)
	rec := serveDocker(t, m, dockerRequest(http.MethodPost, "/containers/abc/start", "", true))
	if rec.Code != http.StatusForbidden ||
		!strings.Contains(rec.Body.String(), protocol.CodeDockerNotAllowed) {
		t.Fatalf("unlabelled start = %d %s", rec.Code, rec.Body.String())
	}
}

func TestContainerListPaginationReachesAgent(t *testing.T) {
	agent := &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		return protocol.DockerContainerList{
			Containers: []protocol.DockerContainer{{ID: "a", Name: "one"}},
			Count:      201, Total: 201, Limit: req.Limit, Offset: req.Offset, HasMore: true,
		}, nil
	}}
	m := enabledModule(agent)
	rec := serveDocker(t, m, dockerRequest(http.MethodGet,
		"/containers?all=1&q=web&limit=50&offset=100", "", true))
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d %s", rec.Code, rec.Body.String())
	}
	last := agent.last()
	if last.Query != "web" || last.Limit != 50 || last.Offset != 100 || !last.All {
		t.Fatalf("request = %+v", last)
	}
	var body protocol.DockerContainerList
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Total != 201 || !body.HasMore || body.Limit != 50 {
		t.Fatalf("body = %+v", body)
	}
}

func TestComposeAcceptsManagedMembers(t *testing.T) {
	agent := &fakeDockerAgent{}
	agent.reply = func(req protocol.DockerManageRequest) (any, error) {
		switch req.Action {
		case protocol.DockerActionCompose:
			return protocol.DockerComposeList{Projects: []protocol.DockerComposeProject{{
				Name: "shop", Containers: []protocol.DockerComposeContainer{{
					ID: "a", Name: "saopanel-shop", Managed: true, AppID: "shop",
				}},
			}}}, nil
		case protocol.DockerActionComposeUp:
			return protocol.DockerComposeResult{Project: "shop", Started: []string{"saopanel-shop"}}, nil
		default:
			return map[string]any{}, nil
		}
	}
	m := enabledModule(agent)
	rec := serveDocker(t, m, dockerRequest(http.MethodPost,
		"/compose/shop/up?confirm=shop", "", true))
	if rec.Code != http.StatusOK {
		t.Fatalf("compose up = %d %s", rec.Code, rec.Body.String())
	}
}

func TestImageAndNetworkListQueriesReachAgent(t *testing.T) {
	agent := &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		switch req.Action {
		case protocol.DockerActionImages:
			return protocol.DockerImageList{Images: []protocol.DockerImage{}, Count: 0}, nil
		case protocol.DockerActionNetworks:
			return protocol.DockerNetworkList{Networks: []protocol.DockerNetwork{}, Count: 0}, nil
		default:
			return map[string]any{}, nil
		}
	}}
	m := enabledModule(agent)
	for _, tc := range []struct {
		path   string
		action string
	}{
		{"/images?q=nginx&limit=20&offset=40", protocol.DockerActionImages},
		{"/networks?q=shop&limit=10&offset=5", protocol.DockerActionNetworks},
	} {
		rec := serveDocker(t, m, dockerRequest(http.MethodGet, tc.path, "", true))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", tc.path, rec.Code, rec.Body.String())
		}
		last := agent.last()
		if last.Action != tc.action || last.Query == "" || last.Limit == 0 {
			t.Fatalf("%s request = %+v", tc.path, last)
		}
	}
}
