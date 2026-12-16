package agentcore

// P4a create route tests: POST /v1/containers takes the create vocabulary
// itself, runs docker.container (write) through the approval gate, and answers
// 201 with the kernel-resolved container instead of the rename's 200.

import (
	"net/http"
	"testing"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/approvaltoken"
	"saopanel/pkg/protocol"
)

func TestAPIDockerContainerCreate(t *testing.T) {
	mgr := &apiDockerManager{data: protocol.DockerCreateResult{
		ID: "c_new", Name: "web-1", Image: "nginx:alpine", Started: true,
		BindRoot:      "/srv/binds/web-1",
		ResolvedBinds: []string{"/srv/binds/web-1/data:/data"},
		CreatedDirs:   []string{"/srv/binds/web-1/data"},
	}}
	s := newDockerHTTPTestServer(t, mgr)
	body := jsonBytes(t, protocol.DockerCreateSpec{
		Image: "nginx:alpine", Name: "web-1", Ports: []string{"8080:80"},
		Env: []string{"TZ=UTC"}, Binds: []string{"./data:/data"},
		BindRoot: "/srv/binds/web-1",
		Restart:  "unless-stopped", Cmd: []string{"nginx", "-g", "daemon off;"},
	})
	rec := apiWriteBody(t, s, http.MethodPost, apiPathContainers, apiTestToken, body, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	call := dockerCall(t, mgr)
	if call.Action != protocol.DockerActionCreate || call.Spec == nil {
		t.Fatalf("request = %+v, want a create spec", call)
	}
	spec := *call.Spec
	if spec.Image != "nginx:alpine" || spec.Name != "web-1" ||
		len(spec.Ports) != 1 || spec.Ports[0] != "8080:80/tcp" ||
		len(spec.Env) != 1 || spec.Env[0] != "TZ=UTC" ||
		len(spec.Binds) != 1 || spec.Binds[0] != "./data:/data" ||
		spec.BindRoot != "/srv/binds/web-1" ||
		spec.Restart != "unless-stopped" || len(spec.Cmd) != 3 {
		t.Fatalf("spec = %+v", spec)
	}
	out := dataAs[protocol.DockerCreateResult](t, envelopeOf(t, rec))
	if out.ID != "c_new" || out.Name != "web-1" || !out.Started ||
		out.BindRoot != "/srv/binds/web-1" || len(out.ResolvedBinds) != 1 ||
		len(out.CreatedDirs) != 1 {
		t.Fatalf("payload = %+v", out)
	}
}

func TestAPIDockerContainerCreateInvalid(t *testing.T) {
	mgr := &apiDockerManager{}
	s := newDockerHTTPTestServer(t, mgr)
	cases := []struct {
		name   string
		body   []byte
		status int
		code   string
	}{
		{"no body", nil, http.StatusUnprocessableEntity, protocol.CodeDockerImageInvalid},
		{"bad image", []byte(`{"image":"../evil"}`),
			http.StatusUnprocessableEntity, protocol.CodeDockerImageInvalid},
		{"bad port", []byte(`{"image":"nginx:alpine","name":"web-1","ports":["not-a-port"]}`),
			http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid},
		{"bad restart", []byte(`{"image":"nginx:alpine","name":"web-1","restart":"sometimes"}`),
			http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid},
		{"relative bind_root", []byte(`{"image":"nginx:alpine","bind_root":"binds/web"}`),
			http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid},
		{"forbidden bind_root", []byte(`{"image":"nginx:alpine","bind_root":"/proc/1"}`),
			http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid},
		{"escaping bind", []byte(`{"image":"nginx:alpine","binds":["./../etc:/etc"]}`),
			http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid},
		// The vocabularies that are not expressible must not be ignored.
		{"privileged", []byte(`{"image":"nginx:alpine","name":"web-1","privileged":true}`),
			http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid},
		{"nested envelope", []byte(`{"spec":{"image":"nginx:alpine"}}`),
			http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid},
		{"broken json", []byte(`{`),
			http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mgr.calls = nil
			wantAPIError(t, apiWriteBody(t, s, http.MethodPost, apiPathContainers,
				apiTestToken, tc.body, nil), tc.status, tc.code)
			if len(mgr.calls) != 0 {
				t.Fatalf("backend reached with %+v", mgr.calls)
			}
		})
	}
}

func TestAPIDockerContainerCreateRouting(t *testing.T) {
	s := newDockerHTTPTestServer(t, &apiDockerManager{})

	// Authentication runs before routing: no token is 401, not a 405 or 403.
	wantAPIError(t, apiWriteBody(t, s, http.MethodPost, apiPathContainers,
		"", []byte(`{"image":"nginx"}`), nil), http.StatusUnauthorized, "unauthenticated")

	rec := apiWriteBody(t, s, http.MethodPut, apiPathContainers, apiTestToken, nil, nil)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD, POST" {
		t.Fatalf("PUT collection: status = %d, Allow = %q", rec.Code, rec.Header().Get("Allow"))
	}
}

func TestAPIDockerContainerCreateApproval(t *testing.T) {
	fx := newApprovalFixture(t)
	mgr := &apiDockerManager{data: protocol.DockerCreateResult{
		ID: "c_new", Name: "web-1", Image: "nginx:alpine", Started: true,
		BindRoot:      "/srv/binds/web-1",
		ResolvedBinds: []string{"/srv/binds/web-1/data:/data"},
		CreatedDirs:   []string{"/srv/binds/web-1/data"},
	}}
	fx.s.docker = mgr
	body := jsonBytes(t, protocol.DockerCreateSpec{Image: "nginx:alpine", Name: "web-1"})

	token := fx.mint(t, apiToolDockerContainer, http.MethodPost, apiPathContainers, body, nil)
	if rec := fx.do(t, http.MethodPost, apiPathContainers, body, token); rec.Code != http.StatusCreated {
		t.Fatalf("approved create: status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.Action != protocol.DockerActionCreate ||
		call.Spec == nil || call.Spec.Image != "nginx:alpine" || call.Spec.Name != "web-1" {
		t.Fatalf("approved create request = %+v", call)
	}

	// Missing, wrong-risk and wrong-body tokens never reach the daemon.
	mgr.calls = nil
	wantAPIError(t, fx.do(t, http.MethodPost, apiPathContainers, body, ""),
		http.StatusForbidden, codeApprovalRequired)

	destructive := func(c *approvaltoken.Claims) { c.Risk = apiApprovalRiskDestructive }
	wrongRisk := fx.mint(t, apiToolDockerContainer, http.MethodPost, apiPathContainers, body, destructive)
	wantAPIError(t, fx.do(t, http.MethodPost, apiPathContainers, body, wrongRisk),
		http.StatusForbidden, codeApprovalRiskMismatch)

	otherBody := jsonBytes(t, protocol.DockerCreateSpec{Image: "nginx:alpine", Name: "web-2"})
	wrongBody := fx.mint(t, apiToolDockerContainer, http.MethodPost, apiPathContainers, otherBody, nil)
	wantAPIError(t, fx.do(t, http.MethodPost, apiPathContainers, body, wrongBody),
		http.StatusForbidden, codeApprovalArgsMismatch)

	if len(mgr.calls) != 0 {
		t.Fatalf("backend reached by a rejected approval: %+v", mgr.calls)
	}
	if n := fx.consumedCount(t); n != 1 {
		t.Fatalf("consumed rows = %d, want the approved create only", n)
	}
}

// TestAPIDockerCreateBackendErrors keeps the create route on the docker_* map:
// a refused bind (dockerctl's own gate) is the same coded error as any other
// Docker action, never a generic 500.
func TestAPIDockerCreateBackendErrors(t *testing.T) {
	mgr := &apiDockerManager{err: dockerctl.Coded(protocol.CodeDockerNotAllowed,
		"挂载路径不在允许目录内")}
	s := newDockerHTTPTestServer(t, mgr)
	wantAPIError(t, apiWriteBody(t, s, http.MethodPost, apiPathContainers, apiTestToken,
		jsonBytes(t, protocol.DockerCreateSpec{Image: "nginx:alpine", Name: "web-1"}),
		nil), http.StatusServiceUnavailable, protocol.CodeDockerNotAllowed)
}
