package agentcore

// P12 export consistency at the compose manager: stop/start address exactly the
// named project, a quiescent project needs no command, and a failed stop is
// reported while leaving the caller able to restart.

import (
	"context"
	"errors"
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

func composeDaemon(t *testing.T, containers string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/version") {
			_, _ = io.WriteString(w, `{"Version":"29.0.0","ApiVersion":"1.45"}`)
			return
		}
		_, _ = io.WriteString(w, containers)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestComposeStopProjectStopsOnlyNamedProject(t *testing.T) {
	m, calls := newTestCompose(t)
	saveForActions(t, m)
	srv := composeDaemon(t, `[
		{"Id":"a","Names":["shop-web-1"],"State":"running",
		 "Labels":{"com.docker.compose.project":"shop","com.docker.compose.service":"web"}},
		{"Id":"b","Names":["other-db-1"],"State":"running",
		 "Labels":{"com.docker.compose.project":"other","com.docker.compose.service":"db"}}]`)
	m.client = dockerctl.NewClient(dockerctl.Options{BaseURL: srv.URL, HTTPClient: srv.Client()})

	running, err := m.StopProject(context.Background(), "shop")
	if err != nil || !running {
		t.Fatalf("StopProject = %v, %v", running, err)
	}
	if len(*calls) != 1 || !strings.HasSuffix((*calls)[0], " stop") ||
		!strings.Contains((*calls)[0], "--project-name shop") ||
		strings.Contains((*calls)[0], "other") {
		t.Fatalf("stop argv = %v", *calls)
	}
	if err := m.StartProject(context.Background(), "shop"); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 2 || !strings.HasSuffix((*calls)[1], " start") ||
		!strings.Contains((*calls)[1], "--project-name shop") {
		t.Fatalf("start argv = %v", *calls)
	}
	for _, call := range *calls {
		if strings.Contains(call, " down") || strings.Contains(call, "--remove-orphans") {
			t.Fatalf("destructive verb on export stop: %v", *calls)
		}
	}
}

func TestComposeStopProjectSkipsQuiescentProject(t *testing.T) {
	m, calls := newTestCompose(t)
	saveForActions(t, m)
	srv := composeDaemon(t, `[
		{"Id":"a","Names":["shop-web-1"],"State":"exited",
		 "Labels":{"com.docker.compose.project":"shop","com.docker.compose.service":"web"}}]`)
	m.client = dockerctl.NewClient(dockerctl.Options{BaseURL: srv.URL, HTTPClient: srv.Client()})

	running, err := m.StopProject(context.Background(), "shop")
	if err != nil || running {
		t.Fatalf("StopProject = %v, %v", running, err)
	}
	if len(*calls) != 0 {
		t.Fatalf("quiescent project ran the CLI: %v", *calls)
	}
}

func TestComposeStopProjectFailureReportsRunning(t *testing.T) {
	m, calls := newTestCompose(t)
	saveForActions(t, m)
	base := m.runCmd
	m.runCmd = func(ctx context.Context, name string, args []string) ([]byte, []byte, error) {
		*calls = append(*calls, name+" "+strings.Join(args, " "))
		if strings.Contains(strings.Join(args, " "), " stop") {
			return []byte("stop failed"), nil, errors.New("exit status 1")
		}
		return base(ctx, name, args)
	}
	srv := composeDaemon(t, `[
		{"Id":"a","Names":["shop-web-1"],"State":"running",
		 "Labels":{"com.docker.compose.project":"shop","com.docker.compose.service":"web"}}]`)
	m.client = dockerctl.NewClient(dockerctl.Options{BaseURL: srv.URL, HTTPClient: srv.Client()})

	running, err := m.StopProject(context.Background(), "shop")
	if err == nil || !running {
		t.Fatalf("StopProject = %v, %v", running, err)
	}
	if len(*calls) != 1 || !strings.HasSuffix((*calls)[0], " stop") {
		t.Fatalf("calls = %v", *calls)
	}
}

func TestComposeStopProjectUnknownProjectIsQuiescent(t *testing.T) {
	m, calls := newTestCompose(t)
	saveForActions(t, m)
	srv := composeDaemon(t, `[
		{"Id":"b","Names":["other-db-1"],"State":"running",
		 "Labels":{"com.docker.compose.project":"other","com.docker.compose.service":"db"}}]`)
	m.client = dockerctl.NewClient(dockerctl.Options{BaseURL: srv.URL, HTTPClient: srv.Client()})

	running, err := m.StopProject(context.Background(), "shop")
	if err != nil || running {
		t.Fatalf("StopProject = %v, %v", running, err)
	}
	if len(*calls) != 0 {
		t.Fatalf("unrelated project ran the CLI: %v", *calls)
	}
}

const twoServiceCompose = `services:
  web:
    image: nginx:alpine
  worker:
    image: busybox
`

// TestComposeExportRestartsOnlyRunningServices: the export stops the whole
// project, but the restart brings back only the services that were running. A
// service the operator had stopped (here a one-shot worker) must not be
// started, a scaled service is named once, and a container still labelled with
// a service the compose file no longer defines is not named on the command
// line, because `compose start <unknown>` would start nothing at all.
func TestComposeExportRestartsOnlyRunningServices(t *testing.T) {
	m, calls := newTestCompose(t)
	if _, err := m.Save(context.Background(), "shop", twoServiceCompose, false); err != nil {
		t.Fatal(err)
	}
	srv := composeDaemon(t, `[
		{"Id":"a","Names":["shop-web-1"],"State":"running",
		 "Labels":{"com.docker.compose.project":"shop","com.docker.compose.service":"web"}},
		{"Id":"a2","Names":["shop-web-2"],"State":"running",
		 "Labels":{"com.docker.compose.project":"shop","com.docker.compose.service":"web"}},
		{"Id":"b","Names":["shop-worker-1"],"State":"exited",
		 "Labels":{"com.docker.compose.project":"shop","com.docker.compose.service":"worker"}},
		{"Id":"c","Names":["shop-old-1"],"State":"running",
		 "Labels":{"com.docker.compose.project":"shop","com.docker.compose.service":"old"}}]`)
	m.client = dockerctl.NewClient(dockerctl.Options{BaseURL: srv.URL, HTTPClient: srv.Client()})

	control := &projectBackupControl{manager: m}
	running, err := control.StopProject(context.Background(), "shop")
	if err != nil || !running {
		t.Fatalf("StopProject = %v, %v", running, err)
	}
	if err := control.StartProject(context.Background(), "shop"); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 2 {
		t.Fatalf("calls = %v, want stop then start", *calls)
	}
	if !strings.HasSuffix((*calls)[0], " stop") {
		t.Fatalf("the stop itself changed: %q", (*calls)[0])
	}
	if !strings.HasSuffix((*calls)[1], " start web") ||
		strings.Contains((*calls)[1], "worker") || strings.Contains((*calls)[1], "old") {
		t.Fatalf("start argv = %q, want only the running service", (*calls)[1])
	}
}

// TestComposeExportRestartsNothingWhenNoServiceWasRunning: the only running
// container belongs to a service the compose file does not define, which
// `compose start` could not bring back either. The restart runs no command, so
// a service the operator had stopped stays stopped.
func TestComposeExportRestartsNothingWhenNoServiceWasRunning(t *testing.T) {
	m, calls := newTestCompose(t)
	saveForActions(t, m)
	srv := composeDaemon(t, `[
		{"Id":"c","Names":["shop-old-1"],"State":"running",
		 "Labels":{"com.docker.compose.project":"shop","com.docker.compose.service":"old"}}]`)
	m.client = dockerctl.NewClient(dockerctl.Options{BaseURL: srv.URL, HTTPClient: srv.Client()})

	control := &projectBackupControl{manager: m}
	running, err := control.StopProject(context.Background(), "shop")
	if err != nil || !running {
		t.Fatalf("StopProject = %v, %v", running, err)
	}
	if err := control.StartProject(context.Background(), "shop"); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 {
		t.Fatalf("the restart ran a command: %v", *calls)
	}
}

// TestComposeExportRestartFallsBackWhenFileUnreadable: a compose file that can
// no longer be parsed leaves the restart with nothing to narrow against, so it
// starts the whole project (what the exporter always did) instead of risking a
// stack left down.
func TestComposeExportRestartFallsBackWhenFileUnreadable(t *testing.T) {
	m, calls := newTestCompose(t)
	saveForActions(t, m)
	srv := composeDaemon(t, `[
		{"Id":"a","Names":["shop-web-1"],"State":"running",
		 "Labels":{"com.docker.compose.project":"shop","com.docker.compose.service":"web"}}]`)
	m.client = dockerctl.NewClient(dockerctl.Options{BaseURL: srv.URL, HTTPClient: srv.Client()})

	control := &projectBackupControl{manager: m}
	if _, err := control.StopProject(context.Background(), "shop"); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(m.root, "shop", composeFileName)
	if err := os.WriteFile(file, []byte("services: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := control.StartProject(context.Background(), "shop"); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 2 || !strings.HasSuffix((*calls)[1], " start") {
		t.Fatalf("start argv = %v, want the whole-project start", *calls)
	}
}

// TestComposeForgetProjectDirKeepsFiles: forgetting a restored project drops
// the persisted directory mapping and nothing else. The files stay, and a
// project that was never persisted is not an error.
func TestComposeForgetProjectDirKeepsFiles(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	m, _ := newComposeAt(t, root)
	m.dirs = newComposeProjectDirs(openComposeDirs(t, root))
	if _, err := m.SaveProject(ctx, composeSaveOptions{
		Project: "shop", Body: goodCompose, Start: false,
	}); err != nil {
		t.Fatal(err)
	}
	if _, found, err := m.lookup(ctx, "shop"); err != nil || !found {
		t.Fatalf("mapping not persisted: found=%v err=%v", found, err)
	}
	if err := m.forgetProjectDir(ctx, "shop"); err != nil {
		t.Fatal(err)
	}
	if _, found, err := m.lookup(ctx, "shop"); err != nil || found {
		t.Fatalf("mapping survived: found=%v err=%v", found, err)
	}
	if _, err := os.Stat(filepath.Join(m.root, "shop", composeFileName)); err != nil {
		t.Fatalf("forget touched the project files: %v", err)
	}
	if err := m.forgetProjectDir(ctx, "shop"); err != nil {
		t.Fatalf("a second forget is not idempotent: %v", err)
	}
	plain, _ := newTestCompose(t)
	if err := plain.forgetProjectDir(ctx, "shop"); err != nil {
		t.Fatalf("a manager without a database failed: %v", err)
	}
	if err := plain.forgetProjectDir(ctx, "../escape"); dockerctl.CodeOf(err) !=
		protocol.CodeDockerComposeInvalid {
		t.Fatalf("an invalid project name was accepted: %v", err)
	}
}

// TestComposeDownProjectDirKeepsVolumes: the rollback down addresses the one
// directory it is given, removes the containers and the networks, and never
// the volumes (no -v).
func TestComposeDownProjectDirKeepsVolumes(t *testing.T) {
	m, calls := newTestCompose(t)
	saveForActions(t, m)
	dir, _, err := m.projectDir(context.Background(), "shop")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.downProjectDir(context.Background(), dir, "shop"); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 {
		t.Fatalf("calls = %v", *calls)
	}
	call := (*calls)[0]
	if !strings.HasSuffix(call, " down --remove-orphans") ||
		!strings.Contains(call, "--project-directory "+dir) ||
		!strings.Contains(call, "--project-name shop") ||
		!strings.Contains(call, "--file "+filepath.Join(dir, composeFileName)) {
		t.Fatalf("down argv = %q", call)
	}
	if strings.Contains(call, "--volumes") || strings.Contains(call, " -v") {
		t.Fatalf("down would remove volumes: %q", call)
	}
	if err := m.downProjectDir(context.Background(), dir, "../escape"); dockerctl.CodeOf(err) !=
		protocol.CodeDockerComposeInvalid {
		t.Fatalf("an invalid project name was accepted: %v", err)
	}
}
