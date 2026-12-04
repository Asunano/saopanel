package dockerctl

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func TestParsePortSpecNormalizes(t *testing.T) {
	cases := []struct{ in, out string }{
		{"80", "80/tcp"},
		{"8080:80", "8080:80/tcp"},
		{"8080:80/udp", "8080:80/udp"},
		{"127.0.0.1:8080:80", "127.0.0.1:8080:80/tcp"},
		{" 8080 : 80 ", "8080:80/tcp"},
	}
	for _, tc := range cases {
		binding, err := ParsePortSpec(tc.in)
		if err != nil {
			t.Fatalf("%q: %v", tc.in, err)
		}
		if got := binding.Spec(); got != tc.out {
			t.Fatalf("%q => %q, want %q", tc.in, got, tc.out)
		}
	}
	for _, bad := range []string{"", "0:80", "8080:0", "8080:70000", "8080:80/sctp", "1:2:3:4", "::1:80:80"} {
		if _, err := ParsePortSpec(bad); CodeOf(err) != protocol.CodeDockerRequestInvalid {
			t.Fatalf("%q must be rejected, got %v", bad, err)
		}
	}
}

func TestNormalizeCreateSpecRejectsLooseValues(t *testing.T) {
	base := func() *protocol.DockerCreateSpec {
		return &protocol.DockerCreateSpec{Image: "nginx:alpine", Name: "web-1"}
	}
	ok, err := base(), error(nil)
	if err = NormalizeCreateSpec(ok); err != nil {
		t.Fatalf("minimal spec: %v", err)
	}
	ok = base()
	ok.Env = []string{"TZ=Asia/Shanghai", "EMPTY_FINE="}
	ok.Ports = []string{"8080:80"}
	ok.Binds = []string{"data:/var/lib/x", "/srv/./app:/app:ro"}
	ok.Restart = "unless-stopped"
	ok.Cmd = []string{"nginx", "-g", "daemon off;"}
	if err := NormalizeCreateSpec(ok); err != nil {
		t.Fatalf("full spec: %v", err)
	}
	if ok.Binds[0] != "data:/var/lib/x" || len(ok.Ports) != 1 || ok.Ports[0] != "8080:80/tcp" {
		t.Fatalf("not canonical: %+v", ok)
	}

	bad := []func(*protocol.DockerCreateSpec){
		func(s *protocol.DockerCreateSpec) { s.Image = "../evil" },
		func(s *protocol.DockerCreateSpec) { s.Name = "" },
		func(s *protocol.DockerCreateSpec) { s.Name = "bad/name" },
		func(s *protocol.DockerCreateSpec) { s.Env = []string{"NOEQUALS"} },
		func(s *protocol.DockerCreateSpec) { s.Env = []string{"1BAD=x"} },
		func(s *protocol.DockerCreateSpec) { s.Env = []string{"K=v\nn"} },
		func(s *protocol.DockerCreateSpec) { s.Restart = "sometimes" },
		func(s *protocol.DockerCreateSpec) { s.Binds = []string{"rel/ative:/data"} },
		func(s *protocol.DockerCreateSpec) { s.Binds = []string{"data:data"} },
		func(s *protocol.DockerCreateSpec) { s.Binds = []string{"data:/../etc"} },
		func(s *protocol.DockerCreateSpec) { s.Binds = []string{"data:/x:sneaky"} },
		func(s *protocol.DockerCreateSpec) { s.Cmd = []string{"sh", ""} },
	}
	for i, mutate := range bad {
		spec := base()
		mutate(spec)
		if err := NormalizeCreateSpec(spec); err == nil {
			t.Fatalf("case %d must be rejected: %+v", i, spec)
		}
	}
}

func TestCreateUserContainerCreatesAndStarts(t *testing.T) {
	var created map[string]any
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1.45/containers/create":
			if r.URL.Query().Get("name") != "web-1" {
				t.Errorf("create name = %q", r.URL.Query().Get("name"))
			}
			_ = json.NewDecoder(r.Body).Decode(&created)
			_, _ = io.WriteString(w, `{"Id":"new-id","Warnings":[]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1.45/containers/new-id/start":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	out, err := client.CreateUserContainer(context.Background(), protocol.DockerCreateSpec{
		Image: "nginx:alpine", Name: "web-1",
		Ports: []string{"8080:80"}, Env: []string{"TZ=UTC"},
		Binds: []string{"data:/data"}, Restart: "always",
		Cmd: []string{"nginx", "-g", "daemon off;"},
	}, nil)
	if err != nil || out.ID != "new-id" || !out.Started || out.Name != "web-1" {
		t.Fatalf("create = %+v err=%v", out, err)
	}
	host := created["HostConfig"].(map[string]any)
	if host["RestartPolicy"].(map[string]any)["Name"] != "always" {
		t.Fatalf("restart = %+v", host["RestartPolicy"])
	}
	binds := host["Binds"].([]any)
	if len(binds) != 1 || binds[0] != "data:/data" {
		t.Fatalf("binds = %+v", binds)
	}
	if env := created["Env"].([]any); len(env) != 1 || env[0] != "TZ=UTC" {
		t.Fatalf("env = %+v", created["Env"])
	}
}

func TestCreateUserContainerRollsBackStartFailure(t *testing.T) {
	removed := false
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1.45/containers/create":
			_, _ = io.WriteString(w, `{"Id":"dead"}`)
		case r.URL.Path == "/v1.45/containers/dead/start":
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"message":"port is already allocated"}`)
		case r.Method == http.MethodDelete && r.URL.Path == "/v1.45/containers/dead":
			if r.URL.Query().Get("force") != "1" {
				t.Errorf("rollback must force: %s", r.URL.RawQuery)
			}
			removed = true
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	_, err := client.CreateUserContainer(context.Background(), protocol.DockerCreateSpec{
		Image: "alpine:3.20", Name: "dead",
	}, nil)
	if err == nil || !removed {
		t.Fatalf("start failure: err=%v removed=%v", err, removed)
	}
	if !strings.Contains(err.Error(), "port is already allocated") {
		t.Fatalf("daemon message lost: %v", err)
	}
}

func TestCreateUserContainerBindRoots(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "site")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()

	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.45/containers/create":
			_, _ = io.WriteString(w, `{"Id":"ok"}`)
		case "/v1.45/containers/ok/start":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	})
	spec := protocol.DockerCreateSpec{Image: "alpine:3.20", Name: "web", Binds: []string{inside + ":/srv"}}
	if _, err := client.CreateUserContainer(context.Background(), spec, []string{root}); err != nil {
		t.Fatalf("inside root: %v", err)
	}
	spec = protocol.DockerCreateSpec{Image: "alpine:3.20", Name: "web", Binds: []string{outside + ":/srv"}}
	if _, err := client.CreateUserContainer(context.Background(), spec, []string{root}); CodeOf(err) != protocol.CodeDockerRequestInvalid {
		t.Fatalf("outside root must be rejected, got %v", err)
	}
	spec = protocol.DockerCreateSpec{Image: "alpine:3.20", Name: "web", Binds: []string{"/etc/passwd:/etc/passwd"}}
	if _, err := client.CreateUserContainer(context.Background(), spec, []string{root}); CodeOf(err) != protocol.CodeDockerRequestInvalid {
		t.Fatalf("host file must be rejected, got %v", err)
	}
	// A symlink pointing out of the root must not tunnel through the check.
	link := filepath.Join(root, "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	spec = protocol.DockerCreateSpec{Image: "alpine:3.20", Name: "web", Binds: []string{link + ":/srv"}}
	if _, err := client.CreateUserContainer(context.Background(), spec, []string{root}); CodeOf(err) != protocol.CodeDockerRequestInvalid {
		t.Fatalf("symlink escape must be rejected, got %v", err)
	}
}

func TestPullCarriesRegistryMessage(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"message":"pull access denied for nope/nope, repository does not exist"}`)
	})
	_, err := client.Pull(context.Background(), "nope/nope:1.0")
	if CodeOf(err) != protocol.CodeDockerImageNotFound {
		t.Fatalf("code = %v", err)
	}
	if !strings.Contains(err.Error(), "pull access denied") {
		t.Fatalf("registry message lost: %v", err)
	}

	client, _ = newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"status":"Pulling"}`+"\n"+
			`{"error":"toomanyrequests: retry after 60s"}`+"\n")
	})
	_, err = client.Pull(context.Background(), "alpine:3.20")
	if CodeOf(err) != protocol.CodeDockerError || !strings.Contains(err.Error(), "toomanyrequests") {
		t.Fatalf("stream error = %v", err)
	}
}

func TestRenameUserContainerReturnsNames(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1.45/containers/web/json":
			_, _ = io.WriteString(w, `{"Id":"abc","Name":"/web","State":{"Status":"running"}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1.45/containers/web/rename":
			if r.URL.Query().Get("name") != "web-2" {
				t.Errorf("rename target = %q", r.URL.Query().Get("name"))
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	out, err := client.RenameUserContainer(context.Background(), "web", "web-2")
	if err != nil || out.From != "web" || out.To != "web-2" || out.ID != "web" {
		t.Fatalf("rename = %+v err=%v", out, err)
	}
	if _, err := client.RenameUserContainer(context.Background(), "web", "bad/name"); CodeOf(err) != protocol.CodeDockerContainerInvalid {
		t.Fatalf("bad name = %v", err)
	}
}
