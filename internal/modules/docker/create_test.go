package docker

import (
	"net/http"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func TestCreateContainerRequiresAllowlistedName(t *testing.T) {
	agent := &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		t.Fatalf("agent must not be called, got %+v", req)
		return nil, nil
	}}
	m := enabledModule(agent, "web-*")
	rec := serveDocker(t, m, dockerRequest(http.MethodPost, "/containers",
		`{"image":"nginx:alpine","name":"db-1"}`, true))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), protocol.CodeDockerNotAllowed) {
		t.Fatalf("create outside allowlist = %d %s", rec.Code, rec.Body.String())
	}
}

func TestCreateContainerGeneratesNameAndAudits(t *testing.T) {
	var got protocol.DockerManageRequest
	agent := &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		got = req
		return protocol.DockerCreateResult{
			ID: "new-id", Name: req.Spec.Name, Image: req.Spec.Image, Started: true,
		}, nil
	}}
	m := enabledModule(agent, "sp-*")
	m.deps.AllowAll = true
	rec := serveDocker(t, m, dockerRequest(http.MethodPost, "/containers",
		`{"image":"nginx:alpine","ports":["8080:80"],"env":["TZ=UTC"]}`, true))
	if rec.Code != http.StatusOK {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	if got.Action != protocol.DockerActionCreate || got.Spec == nil {
		t.Fatalf("request = %+v", got)
	}
	if !strings.HasPrefix(got.Spec.Name, "sp-") {
		t.Fatalf("generated name = %q", got.Spec.Name)
	}
	if len(got.Spec.Ports) != 1 || got.Spec.Ports[0] != "8080:80/tcp" {
		t.Fatalf("ports = %+v", got.Spec.Ports)
	}
	if !strings.Contains(rec.Body.String(), `"started":true`) {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

// P11: the panel validates and forwards bind_root unchanged, and the additive
// response fields survive the BFF hop.
func TestCreateContainerForwardsBindRootAndResolvedFields(t *testing.T) {
	var got protocol.DockerManageRequest
	agent := &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		got = req
		return protocol.DockerCreateResult{
			ID: "new-id", Name: req.Spec.Name, Image: req.Spec.Image, Started: true,
			BindRoot:      "/srv/binds/web-1",
			ResolvedBinds: []string{"/srv/binds/web-1/data:/data"},
			CreatedDirs:   []string{"/srv/binds/web-1/data"},
		}, nil
	}}
	m := enabledModule(agent, "web-1")
	rec := serveDocker(t, m, dockerRequest(http.MethodPost, "/containers",
		`{"image":"nginx:alpine","name":"web-1","bind_root":"/srv/binds/web-1","binds":["./data:/data"]}`, true))
	if rec.Code != http.StatusOK {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	if got.Spec == nil || got.Spec.BindRoot != "/srv/binds/web-1" ||
		len(got.Spec.Binds) != 1 || got.Spec.Binds[0] != "./data:/data" {
		t.Fatalf("forwarded spec = %+v", got.Spec)
	}
	for _, field := range []string{`"bind_root":"/srv/binds/web-1"`,
		`"resolved_binds":["/srv/binds/web-1/data:/data"]`, `"created_dirs":["/srv/binds/web-1/data"]`} {
		if !strings.Contains(rec.Body.String(), field) {
			t.Fatalf("response lost %s: %s", field, rec.Body.String())
		}
	}

	rec = serveDocker(t, m, dockerRequest(http.MethodPost, "/containers",
		`{"image":"nginx:alpine","name":"web-1","bind_root":"/proc/1"}`, true))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("forbidden bind_root = %d %s", rec.Code, rec.Body.String())
	}
}

func TestCreateContainerGeneratedNameExplainsAllowlist(t *testing.T) {
	m := enabledModule(&fakeDockerAgent{}, "web-*")
	rec := serveDocker(t, m, dockerRequest(http.MethodPost, "/containers", `{"image":"nginx:alpine"}`, true))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "自动生成") {
		t.Fatalf("generated name hint = %d %s", rec.Code, rec.Body.String())
	}
}

func TestRenameContainerChecksManagedAndAllowlist(t *testing.T) {
	detail := func(managed bool, appID string) func(protocol.DockerManageRequest) (any, error) {
		return func(req protocol.DockerManageRequest) (any, error) {
			return protocol.DockerContainerDetail{
				DockerContainer: protocol.DockerContainer{
					ID: "web-id", Name: "web", State: "running", Managed: managed, AppID: appID,
				},
			}, nil
		}
	}
	agent := &fakeDockerAgent{reply: detail(true, "nginx")}
	m := enabledModule(agent, "web", "web-2")
	rec := serveDocker(t, m, dockerRequest(http.MethodPost, "/containers/web/rename", `{"name":"web-2"}`, true))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "托管") {
		t.Fatalf("managed rename = %d %s", rec.Code, rec.Body.String())
	}

	agent = &fakeDockerAgent{reply: detail(false, "")}
	m = enabledModule(agent, "web", "web-2")
	rec = serveDocker(t, m, dockerRequest(http.MethodPost, "/containers/web/rename", `{"name":"other"}`, true))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("rename outside allowlist = %d %s", rec.Code, rec.Body.String())
	}

	agent = &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		if req.Action == protocol.DockerActionInspect {
			return protocol.DockerContainerDetail{DockerContainer: protocol.DockerContainer{
				ID: "web-id", Name: "web", State: "running",
			}}, nil
		}
		return protocol.DockerRenameResult{ID: req.ID, From: "web", To: req.Name}, nil
	}}
	m = enabledModule(agent, "web", "web-2")
	rec = serveDocker(t, m, dockerRequest(http.MethodPost, "/containers/web/rename", `{"name":"web-2"}`, true))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"to":"web-2"`) {
		t.Fatalf("rename = %d %s", rec.Code, rec.Body.String())
	}
	if agent.last().Action != protocol.DockerActionRename || agent.last().Name != "web-2" {
		t.Fatalf("request = %+v", agent.last())
	}
}
