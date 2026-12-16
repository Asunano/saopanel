package dockerctl

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"saopanel/pkg/protocol"
)

// createCapture returns a client whose create/start succeed and records the
// daemon's Binds list.
func createCapture(t *testing.T) (*Client, *[]string) {
	t.Helper()
	var binds []string
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.45/containers/create":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			host, _ := body["HostConfig"].(map[string]any)
			raw, _ := host["Binds"].([]any)
			binds = binds[:0]
			for _, item := range raw {
				binds = append(binds, item.(string))
			}
			_, _ = io.WriteString(w, `{"Id":"ok"}`)
		case "/v1.45/containers/ok/start":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	return client, &binds
}

func TestCreateUserContainerRelativeBindsResolveUnderRoot(t *testing.T) {
	client, sent := createCapture(t)
	root := filepath.Join(t.TempDir(), "binds", "web")
	preexisting := filepath.Join(root, "cache")
	if err := os.MkdirAll(preexisting, 0o700); err != nil {
		t.Fatal(err)
	}
	out, err := client.CreateUserContainer(context.Background(), protocol.DockerCreateSpec{
		Image: "alpine:3.20", Name: "web",
		Binds: []string{"./data:/data", "cache:/cache", "./logs/app:/logs:ro"},
	}, nil, root)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	want := []string{
		filepath.Join(root, "data") + ":/data",
		filepath.Join(root, "cache") + ":/cache",
		filepath.Join(root, "logs", "app") + ":/logs:ro",
	}
	if len(*sent) != len(want) {
		t.Fatalf("sent binds = %+v", *sent)
	}
	for i := range want {
		if (*sent)[i] != want[i] {
			t.Fatalf("bind %d = %q, want %q", i, (*sent)[i], want[i])
		}
	}
	if out.BindRoot != root {
		t.Fatalf("bind_root = %q, want %q", out.BindRoot, root)
	}
	// The pre-existing cache/ was created 0700 and must stay untouched and out
	// of created_dirs; only the two new directories are claimed.
	if len(out.CreatedDirs) != 2 ||
		out.CreatedDirs[0] != filepath.Join(root, "data") ||
		out.CreatedDirs[1] != filepath.Join(root, "logs", "app") {
		t.Fatalf("created_dirs = %+v", out.CreatedDirs)
	}
	info, err := os.Stat(filepath.Join(root, "data"))
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o755 {
		t.Fatalf("data dir = %v err=%v", info, err)
	}
	if info, _ := os.Stat(preexisting); info.Mode().Perm() != 0o700 {
		t.Fatalf("pre-existing dir mode changed to %v", info.Mode().Perm())
	}
}

func TestCreateUserContainerLeavesExistingFileBindAlone(t *testing.T) {
	client, sent := createCapture(t)
	root := filepath.Join(t.TempDir(), "binds", "web")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "app.conf")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := client.CreateUserContainer(context.Background(), protocol.DockerCreateSpec{
		Image: "alpine:3.20", Name: "web", Binds: []string{"app.conf:/etc/app.conf:ro"},
	}, nil, root)
	if err != nil {
		t.Fatalf("file bind: %v", err)
	}
	if len(*sent) != 1 || (*sent)[0] != file+":/etc/app.conf:ro" {
		t.Fatalf("sent = %+v", *sent)
	}
	if len(out.CreatedDirs) != 0 {
		t.Fatalf("existing file counted as created: %+v", out.CreatedDirs)
	}
	if info, _ := os.Stat(file); info.Mode().Perm() != 0o600 {
		t.Fatalf("existing file mode changed to %v", info.Mode().Perm())
	}
}

func TestCreateUserContainerNoBindCreatesNoDirectory(t *testing.T) {
	client, sent := createCapture(t)
	root := filepath.Join(t.TempDir(), "binds", "web")
	out, err := client.CreateUserContainer(context.Background(), protocol.DockerCreateSpec{
		Image: "alpine:3.20", Name: "web",
	}, nil, root)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(*sent) != 0 || len(out.ResolvedBinds) != 0 || len(out.CreatedDirs) != 0 {
		t.Fatalf("no-bind create touched mounts: sent=%+v result=%+v", *sent, out)
	}
	if out.BindRoot != root {
		t.Fatalf("bind_root = %q, want %q", out.BindRoot, root)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("no-bind create created %s: %v", root, err)
	}
}

func TestCreateUserContainerCustomBindRootPreserved(t *testing.T) {
	client, sent := createCapture(t)
	root := filepath.Join(t.TempDir(), "custom-binds")
	out, err := client.CreateUserContainer(context.Background(), protocol.DockerCreateSpec{
		Image: "alpine:3.20", Name: "web", BindRoot: root,
		Binds: []string{"data:/data"},
	}, nil, root)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	want := filepath.Join(root, "data") + ":/data"
	if len(*sent) != 1 || (*sent)[0] != want || out.BindRoot != root {
		t.Fatalf("sent=%+v bind_root=%q want %q", *sent, out.BindRoot, want)
	}
}

func TestCreateUserContainerAbsoluteBindStillRootLimited(t *testing.T) {
	client, sent := createCapture(t)
	allowed := t.TempDir()
	site := filepath.Join(allowed, "site")
	if err := os.MkdirAll(site, 0o755); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "binds", "web")
	out, err := client.CreateUserContainer(context.Background(), protocol.DockerCreateSpec{
		Image: "alpine:3.20", Name: "web",
		Binds: []string{site + ":/srv", "data:/data"},
	}, []string{allowed}, root)
	if err != nil {
		t.Fatalf("absolute inside root + relative: %v", err)
	}
	if len(*sent) != 2 || (*sent)[0] != site+":/srv" || (*sent)[1] != filepath.Join(root, "data")+":/data" {
		t.Fatalf("sent = %+v", *sent)
	}
	if out.CreatedDirs[0] != filepath.Join(root, "data") {
		t.Fatalf("created_dirs = %+v", out.CreatedDirs)
	}
	// Absolute paths outside the handed-in roots keep failing, and a relative
	// bind must not become an escape hatch for them.
	outside := t.TempDir()
	rejectedRoot := filepath.Join(t.TempDir(), "binds", "web")
	_, err = client.CreateUserContainer(context.Background(), protocol.DockerCreateSpec{
		Image: "alpine:3.20", Name: "web", Binds: []string{"./data:/data", outside + ":/srv"},
	}, []string{allowed}, rejectedRoot)
	if CodeOf(err) != protocol.CodeDockerRequestInvalid {
		t.Fatalf("outside absolute bind = %v", err)
	}
	// Two-phase validation: a bad absolute bind must not leave the relative
	// bind's directory behind.
	if _, statErr := os.Stat(filepath.Join(rejectedRoot, "data")); !os.IsNotExist(statErr) {
		t.Fatalf("rejected create planted %s/data", rejectedRoot)
	}
}

func TestCreateUserContainerRelativeBindsCannotEscape(t *testing.T) {
	client, sent := createCapture(t)
	root := filepath.Join(t.TempDir(), "binds", "web")
	cases := []string{"../escape:/data", "logs/../../escape:/data", "./a/../..:/data"}
	for _, bind := range cases {
		_, err := client.CreateUserContainer(context.Background(), protocol.DockerCreateSpec{
			Image: "alpine:3.20", Name: "web", Binds: []string{bind},
		}, nil, root)
		if CodeOf(err) != protocol.CodeDockerRequestInvalid {
			t.Fatalf("%q must be rejected, got %v", bind, err)
		}
	}
	if len(*sent) != 0 {
		t.Fatalf("escape reached the daemon: %+v", *sent)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "escape")); !os.IsNotExist(err) {
		t.Fatal("escape directory was created")
	}
}

func TestCreateUserContainerRelativeBindNeedsRoot(t *testing.T) {
	client, _ := createCapture(t)
	_, err := client.CreateUserContainer(context.Background(), protocol.DockerCreateSpec{
		Image: "alpine:3.20", Name: "web", Binds: []string{"data:/data"},
	}, nil, "")
	if CodeOf(err) != protocol.CodeDockerRequestInvalid {
		t.Fatalf("relative bind without root = %v", err)
	}
}

func TestCreateUserContainerRefusesSymlinkedForbiddenRoot(t *testing.T) {
	client, sent := createCapture(t)
	link := filepath.Join(t.TempDir(), "sneaky")
	if err := os.Symlink("/proc", link); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	_, err := client.CreateUserContainer(context.Background(), protocol.DockerCreateSpec{
		Image: "alpine:3.20", Name: "web", Binds: []string{"data:/data"},
	}, nil, link)
	if CodeOf(err) != protocol.CodeDockerRequestInvalid {
		t.Fatalf("symlinked /proc root = %v", err)
	}
	if len(*sent) != 0 {
		t.Fatalf("symlinked forbidden root reached the daemon: %+v", *sent)
	}
}

func TestNormalizeBindRoot(t *testing.T) {
	ok := []struct{ in, out string }{
		{"", ""},
		{"  /srv/binds/web  ", "/srv/binds/web"},
		{"/srv/binds/web/", "/srv/binds/web"},
		{"/opt/saopanel/docker/binds/web", "/opt/saopanel/docker/binds/web"},
	}
	for _, tc := range ok {
		spec := protocol.DockerCreateSpec{Image: "alpine:3.20", BindRoot: tc.in}
		if err := NormalizeCreateSpec(&spec); err != nil || spec.BindRoot != tc.out {
			t.Fatalf("bind_root %q => %q err=%v, want %q", tc.in, spec.BindRoot, err, tc.out)
		}
	}
	bad := []string{"binds/web", "/", "/srv/../etc", "/var/run", "/var/run/docker.sock",
		"/proc", "/proc/1", "/sys", "/dev", "/dev/shm", "/srv/\x01"}
	for _, in := range bad {
		spec := protocol.DockerCreateSpec{Image: "alpine:3.20", BindRoot: in}
		if err := NormalizeCreateSpec(&spec); CodeOf(err) != protocol.CodeDockerRequestInvalid {
			t.Fatalf("bind_root %q must be rejected, got %v", in, err)
		}
	}
}

func TestNormalizeRelativeBindSources(t *testing.T) {
	good := []string{"./data:/data", "data:/data", "logs/app:/logs:ro", "file.conf:/etc/file.conf"}
	for _, bind := range good {
		spec := protocol.DockerCreateSpec{Image: "alpine:3.20", Binds: []string{bind}}
		if err := NormalizeCreateSpec(&spec); err != nil {
			t.Fatalf("%q: %v", bind, err)
		}
		if spec.Binds[0] != bind {
			t.Fatalf("%q canonicalised to %q", bind, spec.Binds[0])
		}
	}
	bad := []string{"..:/data", "../x:/data", "a/../../x:/data", ":/data", "./:/data"}
	for _, bind := range bad {
		spec := protocol.DockerCreateSpec{Image: "alpine:3.20", Binds: []string{bind}}
		err := NormalizeCreateSpec(&spec)
		if err == nil || CodeOf(err) != protocol.CodeDockerRequestInvalid {
			t.Fatalf("%q must be rejected, got %v", bind, err)
		}
	}
}

// TestRelativeBindThroughSymlinkPlantsNothingOutsideRoot closes the window
// between the lexical check and the symlink check: a link in the middle of a
// relative source must not make the agent create a root-owned directory
// outside the bind root before the request is refused.
func TestRelativeBindThroughSymlinkPlantsNothingOutsideRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	_, _, _, err := userBinds([]string{"link/planted:/data"}, nil, root)
	if err == nil {
		t.Fatal("a bind through a symlink out of the root must be refused")
	}
	planted := filepath.Join(outside, "planted")
	if _, statErr := os.Stat(planted); statErr == nil {
		t.Fatalf("a directory was planted outside the bind root at %s", planted)
	}
}
