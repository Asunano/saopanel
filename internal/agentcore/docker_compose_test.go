package agentcore

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// newComposeAt builds a manager rooted at root whose CLI calls are captured,
// never executed.
func newComposeAt(t *testing.T, root string) (*composeManager, *[]string) {
	t.Helper()
	var calls []string
	m := newComposeManager(root, dockerctl.NewClient(dockerctl.Options{}))
	m.runCmd = func(_ context.Context, name string, args []string) ([]byte, []byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return []byte("ok"), nil, nil
	}
	return m, &calls
}

// newTestCompose builds a manager in a fresh install root.
func newTestCompose(t *testing.T) (*composeManager, *[]string) {
	t.Helper()
	return newComposeAt(t, t.TempDir())
}

const goodCompose = `services:
  web:
    image: nginx:alpine
    ports:
      - "8080:80"
`

func TestComposeSaveWritesFileAndStarts(t *testing.T) {
	m, calls := newTestCompose(t)
	out, err := m.Save(context.Background(), "shop", goodCompose, true)
	if err != nil {
		t.Fatal(err)
	}
	if out.Project != "shop" || out.Bytes != len(goodCompose) ||
		len(out.Services) != 1 || out.Services[0] != "web" {
		t.Fatalf("save = %+v", out)
	}
	path := filepath.Join(m.root, "shop", "compose.yaml")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("file missing: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o, want 600", info.Mode().Perm())
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != goodCompose {
		t.Fatalf("content = %q", raw)
	}
	if len(*calls) != 1 || !strings.HasSuffix((*calls)[0], "up -d --remove-orphans") {
		t.Fatalf("calls = %v", *calls)
	}
	if !strings.Contains((*calls)[0], "--project-name shop") {
		t.Fatalf("project name missing: %s", (*calls)[0])
	}
}

// TestComposeSaveRefusesStructuralErrors keeps the hard errors. Since the
// admin policy change, privileged, host namespaces, capabilities, devices, the
// Docker socket and host binds are accepted with a warning; only a document
// that cannot be parsed or stored, or that names an invalid project, is refused.
func TestComposeSaveRefusesStructuralErrors(t *testing.T) {
	m, calls := newTestCompose(t)
	cases := map[string]string{
		"empty":                 "",
		"whitespace":            " \n\t\n",
		"no services":           "version: \"3\"\n",
		"empty services":        "services: {}\n",
		"bad yaml":              "services: [\n",
		"service not a mapping": "services:\n  a: nginx\n",
	}
	for name, body := range cases {
		if _, err := m.Save(context.Background(), "x", body, true); err == nil {
			t.Fatalf("%s must be refused", name)
		}
	}
	if _, err := m.Save(context.Background(), "bad/name", goodCompose, false); err == nil {
		t.Fatal("an invalid project name must be refused")
	}
	if len(*calls) != 0 {
		t.Fatalf("refused files must not reach the CLI: %v", *calls)
	}
	if _, err := os.Stat(filepath.Join(m.root, "x")); err == nil {
		t.Fatal("a refused file must not be written")
	}
}

func TestComposeFileAndRemove(t *testing.T) {
	m, calls := newTestCompose(t)
	if _, err := m.Save(context.Background(), "shop", goodCompose, false); err != nil {
		t.Fatal(err)
	}
	file, err := m.File(context.Background(), "shop")
	if err != nil || file.Content != goodCompose || len(file.Services) != 1 {
		t.Fatalf("file = %+v err=%v", file, err)
	}
	if _, err := m.File(context.Background(), "missing"); dockerctl.CodeOf(err) != protocol.CodeDockerComposeNotFound {
		t.Fatalf("missing file = %v", err)
	}
	if _, err := m.Remove(context.Background(), "shop", "wrong", false); dockerctl.CodeOf(err) != protocol.CodeDockerConfirmInvalid {
		t.Fatalf("confirm = %v", err)
	}
	out, err := m.Remove(context.Background(), "shop", "shop", true)
	if err != nil || !out.Removed || !out.RemovedVolumes {
		t.Fatalf("remove = %+v err=%v", out, err)
	}
	if !strings.HasSuffix((*calls)[len(*calls)-1], "down --remove-orphans --volumes") {
		t.Fatalf("down argv = %s", (*calls)[len(*calls)-1])
	}
	if _, err := os.Stat(filepath.Join(m.root, "shop")); err == nil {
		t.Fatal("project dir must be gone")
	}
}

func TestComposeProjectsMergesStoredFiles(t *testing.T) {
	m, _ := newTestCompose(t)
	if _, err := m.Save(context.Background(), "shop", goodCompose, false); err != nil {
		t.Fatal(err)
	}
	// The daemon answers with one labelled project that has no file.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/version") {
			_, _ = io.WriteString(w, `{"Version":"29.0.0","ApiVersion":"1.45"}`)
			return
		}
		_, _ = io.WriteString(w, `[{"Id":"a","Names":["other-1"],"State":"running",
			"Labels":{"com.docker.compose.project":"other","com.docker.compose.service":"app"}}]`)
	}))
	defer srv.Close()
	m.client = dockerctl.NewClient(dockerctl.Options{BaseURL: srv.URL, HTTPClient: srv.Client()})
	list, err := m.Projects(context.Background())
	if err != nil || list.Count != 2 {
		t.Fatalf("list = %+v err=%v", list, err)
	}
	byName := map[string]protocol.DockerComposeProject{}
	for _, p := range list.Projects {
		byName[p.Name] = p
	}
	if !byName["shop"].PanelManaged || byName["shop"].Source == "" {
		t.Fatalf("stored project = %+v", byName["shop"])
	}
	if byName["other"].PanelManaged || len(byName["other"].Containers) != 1 {
		t.Fatalf("labelled project = %+v", byName["other"])
	}
}
