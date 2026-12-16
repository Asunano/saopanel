package docker

import (
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

const testCompose = "services:\n  web:\n    image: nginx:alpine\n"

func composeAgent() *fakeDockerAgent {
	return &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		switch req.Action {
		case protocol.DockerActionComposeSave, protocol.DockerActionComposeApply:
			return protocol.DockerComposeSaveResult{
				Project: req.Project, Path: "/opt/saopanel/docker/compose/" + req.Project + "/compose.yaml",
				Bytes: len(req.YAML), Services: []string{"web"}, Output: "started",
				Warnings: []string{"服务 web: privileged（容器获得接近宿主 root 的权限）"},
			}, nil
		case protocol.DockerActionComposeFile:
			return protocol.DockerComposeFile{
				Project: req.Project, Content: testCompose, Size: len(testCompose),
				Services: []string{"web"},
			}, nil
		case protocol.DockerActionComposeLogs:
			return protocol.DockerComposeLogs{Project: req.Project, Logs: "log line"}, nil
		case protocol.DockerActionComposeRemove:
			return protocol.DockerComposeRemoveResult{
				Project: req.Project, Removed: true, RemovedVolumes: req.RemoveVolumes,
			}, nil
		case protocol.DockerActionComposeStorage:
			return protocol.DockerComposeStorage{
				DockerRoot: "/opt/saopanel/docker", DataRoot: "/opt/saopanel/docker/data",
				ComposeRoot: "/opt/saopanel/docker/compose",
				BindsRoot:   "/opt/saopanel/docker/binds",
				BackupsRoot: "/opt/saopanel/docker/backups/compose",
			}, nil
		default:
			return nil, nil
		}
	}}
}

func TestDockerComposeFileRoutes(t *testing.T) {
	agent := composeAgent()
	m := enabledModule(agent, "web")

	rec := serveDocker(t, m, dockerRequest(http.MethodPost, "/compose",
		`{"project":"shop","yaml":`+jsonString(testCompose)+`}`, true))
	if rec.Code != http.StatusOK || agent.last().Action != protocol.DockerActionComposeSave ||
		agent.last().Project != "shop" || agent.last().YAML != testCompose {
		t.Fatalf("create = %d %s req=%+v", rec.Code, rec.Body.String(), agent.last())
	}
	// The BFF returns the agent's warnings unchanged: the UI reads the same
	// field from the direct agent route and from the module route.
	if !strings.Contains(rec.Body.String(), "privileged") {
		t.Fatalf("compose warnings missing from the module response: %s", rec.Body.String())
	}

	rec = serveDocker(t, m, dockerRequest(http.MethodPut, "/compose/shop",
		`{"yaml":`+jsonString(testCompose)+`,"env":"TZ=UTC","project_dir":"/srv/shop","pull":true,"up":false}`,
		true))
	if rec.Code != http.StatusOK || agent.last().Action != protocol.DockerActionComposeSave ||
		agent.last().Project != "shop" || agent.last().ProjectDir != "/srv/shop" ||
		!agent.last().Pull || agent.last().Up == nil || *agent.last().Up {
		t.Fatalf("update = %d %s req=%+v", rec.Code, rec.Body.String(), agent.last())
	}

	rec = serveDocker(t, m, dockerRequest(http.MethodGet, "/compose/shop/file", "", true))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "nginx:alpine") {
		t.Fatalf("file = %d %s", rec.Code, rec.Body.String())
	}

	rec = serveDocker(t, m, dockerRequest(http.MethodPost, "/compose/shop/apply", "", true))
	if rec.Code != http.StatusOK || agent.last().Action != protocol.DockerActionComposeApply {
		t.Fatalf("apply = %d %s", rec.Code, rec.Body.String())
	}

	rec = serveDocker(t, m, dockerRequest(http.MethodGet, "/compose/shop/logs?tail=50", "", true))
	if rec.Code != http.StatusOK || agent.last().Tail != 50 {
		t.Fatalf("logs = %d %s tail=%d", rec.Code, rec.Body.String(), agent.last().Tail)
	}

	rec = serveDocker(t, m, dockerRequest(http.MethodGet, "/compose/storage", "", true))
	if rec.Code != http.StatusOK || agent.last().Action != protocol.DockerActionComposeStorage ||
		!strings.Contains(rec.Body.String(), "/opt/saopanel/docker/compose") {
		t.Fatalf("storage = %d %s req=%+v", rec.Code, rec.Body.String(), agent.last())
	}

	rec = serveDocker(t, m, dockerRequest(http.MethodDelete,
		"/compose/shop?confirm=shop&remove_volumes=1", "", true))
	if rec.Code != http.StatusOK || agent.last().Action != protocol.DockerActionComposeRemove ||
		!agent.last().RemoveVolumes {
		t.Fatalf("remove = %d %s req=%+v", rec.Code, rec.Body.String(), agent.last())
	}
}

func TestDockerComposeSaveValidation(t *testing.T) {
	m := enabledModule(&fakeDockerAgent{reply: func(protocol.DockerManageRequest) (any, error) {
		return nil, dockerctl.Coded(protocol.CodeDockerConfirmInvalid, "请准确输入 Compose 项目名确认删除")
	}}, "web")
	rec := serveDocker(t, m, dockerRequest(http.MethodPost, "/compose", `{"project":"shop"}`, true))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("missing yaml = %d %s", rec.Code, rec.Body.String())
	}
	rec = serveDocker(t, m, dockerRequest(http.MethodPost, "/compose",
		`{"project":"bad/name","yaml":"services: {}"}`, true))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad project = %d %s", rec.Code, rec.Body.String())
	}
	rec = serveDocker(t, m, dockerRequest(http.MethodDelete, "/compose/shop?confirm=x", "", true))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("delete without agent error = %d %s", rec.Code, rec.Body.String())
	}
}

func jsonString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\n':
			b.WriteString(`\n`)
		case '"':
			b.WriteString(`\"`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
