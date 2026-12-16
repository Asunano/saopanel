package agentcore

// P11 follow-up: the admin policy change on Compose risk.
//
// A dangerous Compose option is allowed with a warning, never refused. These
// tests pin the new boundary: what is still a hard error (unusable document,
// invalid project name/directory, relative volume traversal) and what is now
// stored verbatim and reported (privileged, host namespaces, capabilities,
// devices, the Docker socket, host binds, an out-of-project build context).

import (
	"context"
	"fmt"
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

// TestComposeDangerousSettingsAreWarnedAndSaved is the policy change itself:
// each body saves, starts, keeps the exact bytes and returns the warning that
// names both the service and the key.
func TestComposeDangerousSettingsAreWarnedAndSaved(t *testing.T) {
	m, calls := newTestCompose(t)
	for _, tc := range composeRiskCases {
		assertComposeRiskSaved(t, m, tc)
	}
	if len(*calls) != len(composeRiskCases) {
		t.Fatalf("CLI calls = %v, want one up per saved project", *calls)
	}
	if !strings.HasSuffix((*calls)[len(*calls)-1], "up -d --remove-orphans") {
		t.Fatalf("last call = %s, want the normal up", (*calls)[len(*calls)-1])
	}
}

type composeRiskCase struct {
	name string
	body string
	want []string
}

var composeRiskCases = []composeRiskCase{
	{
		name: "privileged",
		body: "services:\n  a:\n    image: x\n    privileged: true\n",
		want: []string{"服务 a: privileged（容器获得接近宿主 root 的权限）"},
	},
	{
		name: "network-host",
		body: "services:\n  a:\n    image: x\n    network_mode: host\n",
		want: []string{"服务 a: network_mode=host（容器与宿主共享网络命名空间）"},
	},
	{
		name: "pid-host",
		body: "services:\n  a:\n    image: x\n    pid: host\n",
		want: []string{"服务 a: pid=host（容器可看到并操作宿主进程）"},
	},
	{
		name: "ipc-host",
		body: "services:\n  a:\n    image: x\n    ipc: host\n",
		want: []string{"服务 a: ipc=host（容器与宿主共享 IPC 命名空间）"},
	},
	{
		name: "userns-host",
		body: "services:\n  a:\n    image: x\n    userns_mode: host\n",
		want: []string{"服务 a: userns_mode=host（容器使用宿主用户命名空间）"},
	},
	{
		name: "docker-socket",
		body: "services:\n  a:\n    image: x\n    volumes:\n      - /var/run/docker.sock:/var/run/docker.sock\n",
		want: []string{"服务 a: volumes（挂载 /var/run/docker.sock，容器可控制宿主 Docker 守护进程）"},
	},
	{
		name: "cap-add",
		body: "services:\n  a:\n    image: x\n    cap_add:\n      - SYS_ADMIN\n",
		want: []string{"服务 a: cap_add（授予容器额外内核能力）"},
	},
	{
		name: "devices",
		body: "services:\n  a:\n    image: x\n    devices:\n      - /dev/kvm\n",
		want: []string{"服务 a: devices（容器可直接访问宿主设备）"},
	},
	{
		name: "host-etc",
		body: "services:\n  a:\n    image: x\n    volumes:\n      - /etc:/hostetc:ro\n",
		want: []string{"服务 a: volumes（挂载宿主路径 /etc，位于面板 www/data 之外）"},
	},
	{
		name: "host-run-parent",
		body: "services:\n  a:\n    image: x\n    volumes:\n      - /var/run:/hostrun\n",
		want: []string{"服务 a: volumes（挂载宿主路径 /var/run，位于面板 www/data 之外）"},
	},
	{
		name: "long-bind-etc",
		body: "services:\n  a:\n    image: x\n    volumes:\n      - type: bind\n        source: /etc\n        target: /hostetc\n",
		want: []string{"服务 a: volumes（挂载宿主路径 /etc，位于面板 www/data 之外）"},
	},
	{
		name: "build-absolute",
		body: "services:\n  a:\n    build:\n      context: /\n",
		want: []string{"服务 a: build.context（/ 位于项目目录之外）"},
	},
	{
		name: "build-escape",
		body: "services:\n  a:\n    build:\n      context: ../outside\n",
		want: []string{"服务 a: build.context（../outside 位于项目目录之外）"},
	},
	{
		name: "build-remote",
		body: "services:\n  a:\n    build:\n      context: https://example.com/repo.git\n",
		want: []string{"服务 a: build.context（https://example.com/repo.git 从远程地址构建，需要网络访问）"},
	},
}

func assertComposeRiskSaved(t *testing.T, m *composeManager, tc composeRiskCase) {
	t.Helper()
	project := "risk-" + tc.name
	out, err := m.Save(context.Background(), project, tc.body, true)
	if err != nil {
		t.Fatalf("%s must be saved, got %v", tc.name, err)
	}
	if !out.Started || len(out.Services) != 1 || out.Services[0] != "a" {
		t.Fatalf("%s save = %+v", tc.name, out)
	}
	if len(out.Warnings) != len(tc.want) {
		t.Fatalf("%s warnings = %v, want %v", tc.name, out.Warnings, tc.want)
	}
	for i, want := range tc.want {
		if out.Warnings[i] != want {
			t.Fatalf("%s warning[%d] = %q, want %q", tc.name, i, out.Warnings[i], want)
		}
	}
	raw, err := os.ReadFile(out.Path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != tc.body {
		t.Fatalf("%s stored bytes changed:\n%s", tc.name, raw)
	}
}

// TestComposeWarningNamesServiceAndKey pins the required wording on the exact
// example from the policy: "服务 3xui: cap_add".
func TestComposeWarningNamesServiceAndKey(t *testing.T) {
	_, warnings, err := validateComposeFile(
		"services:\n  3xui:\n    image: x\n    cap_add:\n      - NET_ADMIN\n",
		composePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	want := "服务 3xui: cap_add（授予容器额外内核能力）"
	if len(warnings) != 1 || warnings[0] != want {
		t.Fatalf("warnings = %v, want %q", warnings, want)
	}
}

// TestComposeSafeSettingsCarryNoWarning keeps the warning list meaningful: a
// project-relative bind, a named volume and a project-relative build are quiet.
func TestComposeSafeSettingsCarryNoWarning(t *testing.T) {
	m, _ := newTestCompose(t)
	body := "services:\n  web:\n" +
		"    build:\n      context: .\n      dockerfile: Dockerfile\n" +
		"    volumes:\n      - ./data:/data\n      - cache:/cache\n"
	out, err := m.Save(context.Background(), "quiet", body, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Warnings) != 0 {
		t.Fatalf("safe compose warnings = %v", out.Warnings)
	}
}

// TestComposeStructuralBoundsStillError keeps the hard errors: 64 services is
// the ceiling, 65 is refused, and a file above 128 KiB never reaches YAML.
func TestComposeStructuralBoundsStillError(t *testing.T) {
	m, calls := newTestCompose(t)
	atLimit := composeManyServices(64)
	services, warnings, err := validateComposeFile(atLimit, m.policy(m.defaultDir("many")))
	if err != nil || len(services) != 64 || len(warnings) != 0 {
		t.Fatalf("64 services: services=%v warnings=%v err=%v", services, warnings, err)
	}
	if _, err := m.Save(context.Background(), "many", composeManyServices(65), false); err == nil ||
		!strings.Contains(err.Error(), "64") {
		t.Fatalf("65 services = %v, want the 64-service error", err)
	}
	oversized := strings.Repeat("#", composeFileLimit+1)
	if _, err := m.Save(context.Background(), "many", oversized, false); err == nil ||
		!strings.Contains(err.Error(), "128 KiB") {
		t.Fatalf("oversized file = %v, want the 128 KiB error", err)
	}
	if len(*calls) != 0 {
		t.Fatalf("refused files reached the CLI: %v", *calls)
	}
	if _, err := os.Stat(filepath.Join(m.root, "many")); err == nil {
		t.Fatal("a refused file must not be written")
	}
}

func composeManyServices(n int) string {
	var b strings.Builder
	b.WriteString("services:\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "  svc%d:\n    image: x\n", i)
	}
	return b.String()
}

// TestComposePathTraversalStillRefused is the other half of the policy: an
// explicit absolute host path is a warning, but a relative source that climbs
// out of the project directory is still a malformed panel file.
func TestComposePathTraversalStillRefused(t *testing.T) {
	m, calls := newTestCompose(t)
	cases := map[string]string{
		"short":           "services:\n  a:\n    image: x\n    volumes:\n      - ../../etc:/hostetc\n",
		"absolute-dotdot": "services:\n  a:\n    image: x\n    volumes:\n      - /srv/../etc:/hostetc\n",
		"long": "services:\n  a:\n    image: x\n    volumes:\n" +
			"      - type: bind\n        source: ../etc\n        target: /hostetc\n",
		"dockerfile": "services:\n  a:\n    build:\n      context: .\n      dockerfile: ../Dockerfile\n",
	}
	for name, body := range cases {
		if _, err := m.Save(context.Background(), "traverse", body, false); err == nil ||
			!strings.Contains(err.Error(), "被拒绝的配置") {
			t.Fatalf("%s traversal = %v, want the compose policy error", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(m.root, "traverse")); err == nil {
		t.Fatal("a traversal file must not be written")
	}
	// P11's project-directory rule is untouched: a traversing custom directory
	// is refused before a mapping is stored or a file is written.
	_, err := m.SaveProject(context.Background(), composeSaveOptions{
		Project: "traverse", Body: goodCompose, ProjectDir: "/srv/../etc",
	})
	if err == nil || !strings.Contains(err.Error(), "..") {
		t.Fatalf("project dir traversal = %v", err)
	}
	if len(*calls) != 0 {
		t.Fatalf("a traversal reached the CLI: %v", *calls)
	}
}

// TestComposeSavePullFailureKeepsWarningsAndSkipsUp: a failed pull still stops
// before up, and the partial save result already carries the risk warnings.
func TestComposeSavePullFailureKeepsWarningsAndSkipsUp(t *testing.T) {
	m, calls := newActionCompose(t, "pull")
	body := "services:\n  web:\n    image: nginx:alpine\n    privileged: true\n"
	out, err := m.SaveProject(context.Background(), composeSaveOptions{
		Project: "shop", Body: body, Start: true, Pull: true,
	})
	if err == nil || !strings.Contains(err.Error(), "pull") {
		t.Fatalf("err = %v, want the pull failure", err)
	}
	if out.Started || out.Pulled || len(out.Warnings) == 0 {
		t.Fatalf("partial save = %+v", out)
	}
	if len(*calls) != 1 || !strings.HasSuffix((*calls)[0], " pull") {
		t.Fatalf("up ran after a failed pull: %v", *calls)
	}
}

// TestComposeProjectsCarryWarnings proves GET /compose can show the risk of a
// stored file without a second read: the stored half carries the warnings and
// the daemon-labelled merge keeps them.
func TestComposeProjectsCarryWarnings(t *testing.T) {
	m, _ := newTestCompose(t)
	body := "services:\n  web:\n    image: nginx\n    privileged: true\n"
	if _, err := m.Save(context.Background(), "risk", body, false); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/version") {
			_, _ = io.WriteString(w, `{"Version":"29.0.0","ApiVersion":"1.45"}`)
			return
		}
		_, _ = io.WriteString(w, `[
			{"Id":"a","Names":["risk-1"],"State":"running",
			 "Labels":{"com.docker.compose.project":"risk","com.docker.compose.service":"web"}},
			{"Id":"b","Names":["other-1"],"State":"running",
			 "Labels":{"com.docker.compose.project":"other","com.docker.compose.service":"app"}}]`)
	}))
	defer srv.Close()
	m.client = dockerctl.NewClient(dockerctl.Options{BaseURL: srv.URL, HTTPClient: srv.Client()})

	list, err := m.Projects(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]protocol.DockerComposeProject{}
	for _, p := range list.Projects {
		byName[p.Name] = p
	}
	risk := byName["risk"]
	if !risk.PanelManaged || len(risk.Warnings) != 1 ||
		risk.Warnings[0] != "服务 web: privileged（容器获得接近宿主 root 的权限）" {
		t.Fatalf("stored project = %+v", risk)
	}
	if len(byName["other"].Warnings) != 0 {
		t.Fatalf("a label-only project must not invent warnings: %+v", byName["other"])
	}
}

// TestAPIComposeWarningsWire pins both wire shapes of the change: the save
// result and a project list row carry "warnings", and an empty list is omitted
// so an older client sees the old document shape.
func TestAPIComposeWarningsWire(t *testing.T) {
	want := []string{"服务 web: privileged（容器获得接近宿主 root 的权限）"}
	mgr := &apiDockerManager{data: protocol.DockerComposeSaveResult{
		Project: "shop", Services: []string{"web"}, Warnings: want,
	}}
	s := newDockerHTTPTestServer(t, mgr)
	save := func() *httptest.ResponseRecorder {
		return apiWriteBody(t, s, http.MethodPut, apiPathCompose+"/shop", apiTestToken,
			jsonBytes(t, map[string]string{"yaml": "services:\n  web:\n    image: x\n"}),
			composeJSONHeaders())
	}
	rec := save()
	if rec.Code != http.StatusOK {
		t.Fatalf("save status = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[protocol.DockerComposeSaveResult](t, envelopeOf(t, rec))
	if len(out.Warnings) != 1 || out.Warnings[0] != want[0] {
		t.Fatalf("save warnings = %v", out.Warnings)
	}
	if !strings.Contains(rec.Body.String(), `"warnings"`) {
		t.Fatalf("save warnings missing from the wire: %s", rec.Body)
	}

	mgr.calls = nil
	mgr.data = protocol.DockerComposeList{
		Projects: []protocol.DockerComposeProject{
			{Name: "shop", Services: []string{"web"}, Warnings: want},
		},
		Count: 1,
	}
	rec = apiGet(t, s, apiPathCompose, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d (%s)", rec.Code, rec.Body)
	}
	list := dataAs[protocol.DockerComposeList](t, envelopeOf(t, rec))
	if len(list.Projects) != 1 || len(list.Projects[0].Warnings) != 1 ||
		list.Projects[0].Warnings[0] != want[0] {
		t.Fatalf("list warnings = %+v", list)
	}
	if !strings.Contains(rec.Body.String(), `"warnings"`) {
		t.Fatalf("list warnings missing from the wire: %s", rec.Body)
	}

	mgr.data = protocol.DockerComposeSaveResult{Project: "shop"}
	if rec := save(); strings.Contains(rec.Body.String(), `"warnings"`) {
		t.Fatalf("empty warnings must be omitted: %s", rec.Body)
	}
}
