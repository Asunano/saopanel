package docker

import (
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

func hostAgent(status protocol.DockerHostStatus, err error) *fakeDockerAgent {
	return &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		switch req.Action {
		case protocol.DockerActionHost, protocol.DockerActionHostInstall:
			return status, err
		default:
			t := status
			_ = t
			return nil, err
		}
	}}
}

func TestDockerHostIsReadableWhileDisabled(t *testing.T) {
	agent := &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		return protocol.DockerHostStatus{
			PackageManager: "apt-get", Init: "systemd", Socket: "/var/run/docker.sock",
		}, nil
	}}
	m := New(Deps{}) // disabled: the whole point of the host route
	m.SetAgent(agent)

	rec := serveDocker(t, m, dockerRequest(http.MethodGet, "/host", "", true))
	if rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"package_manager":"apt-get"`) {
		t.Fatalf("host while disabled = %d %s", rec.Code, rec.Body.String())
	}
	if agent.last().Action != protocol.DockerActionHost {
		t.Fatalf("action = %q", agent.last().Action)
	}
	// Every management route keeps answering docker_disabled.
	rec = serveDocker(t, m, dockerRequest(http.MethodGet, "/containers", "", true))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("containers while disabled = %d", rec.Code)
	}
}

func TestDockerHostRequiresAdmin(t *testing.T) {
	m := enabledModule(&fakeDockerAgent{}, "web")
	rec := serveDocker(t, m, dockerRequest(http.MethodGet, "/host", "", false))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("host without admin = %d", rec.Code)
	}
	rec = serveDocker(t, m, dockerRequest(http.MethodPost, "/install", `{"confirm":"安装 Docker"}`, false))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("install without admin = %d", rec.Code)
	}
}

func TestDockerInstallAcceptedAndErrorsMapped(t *testing.T) {
	running := protocol.DockerHostStatus{
		PackageManager: "apt-get", Init: "systemd",
		Install: &protocol.DockerInstallState{Running: true, Steps: []protocol.DockerInstallStep{
			{Title: "更新软件源", State: protocol.DockerStepRunning},
		}},
	}
	m := enabledModule(hostAgent(running, nil), "web")
	rec := serveDocker(t, m, dockerRequest(http.MethodPost, "/install",
		`{"confirm":"安装 Docker"}`, true))
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"running":true`) {
		t.Fatalf("install = %d %s", rec.Code, rec.Body.String())
	}

	m = enabledModule(hostAgent(protocol.DockerHostStatus{}, dockerctl.Coded(
		protocol.CodeDockerConfirmInvalid, "请输入“安装 Docker”确认")), "web")
	rec = serveDocker(t, m, dockerRequest(http.MethodPost, "/install", `{"confirm":"x"}`, true))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad confirm = %d %s", rec.Code, rec.Body.String())
	}

	m = enabledModule(hostAgent(protocol.DockerHostStatus{}, dockerctl.Coded(
		protocol.CodeDockerConflict, "已经有一个 Docker 安装任务在运行")), "web")
	rec = serveDocker(t, m, dockerRequest(http.MethodPost, "/install",
		`{"confirm":"安装 Docker"}`, true))
	if rec.Code != http.StatusConflict {
		t.Fatalf("busy = %d %s", rec.Code, rec.Body.String())
	}

	rec = serveDocker(t, m, dockerRequest(http.MethodPost, "/install", `{"nope":1}`, true))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown field = %d %s", rec.Code, rec.Body.String())
	}
}
