package agentcore

// Regression tests for the 2026-12-13 compose audit, part two: project
// directories, action budgets and the override files a restored bundle carries
// (CP-8, CP-9, CP-10, BC-10). Part one is
// docker_compose_audit_regression_test.go.

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// CP-8: a tampered mapping (a ".." segment, or a directory replaced by a
// symlink) is refused by every verb, not only by save and remove.
func TestComposeTamperedRowRefusedByEveryVerb(t *testing.T) {
	ctx := context.Background()
	m, calls := newTestCompose(t)
	db := openComposeDirs(t, m.layout.Root())
	m.dirs = newComposeProjectDirs(db)
	real := writeComposeDir(t, filepath.Join(t.TempDir(), "real"))
	other := writeComposeDir(t, filepath.Join(t.TempDir(), "other"))
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(other, link); err != nil {
		t.Fatal(err)
	}
	for project, dir := range map[string]string{"dotdot": real + "/../real", "linky": link} {
		if err := m.dirs.Upsert(ctx, composeProjectRecord{
			Project: project, Dir: dir, Source: sourceDirCustom,
		}); err != nil {
			t.Fatal(err)
		}
		for name, call := range projectVerbs(ctx, m, project) {
			if err := call(); dockerctl.CodeOf(err) != protocol.CodeDockerComposeInvalid {
				t.Fatalf("%s on the tampered row %q = %v, want compose invalid", name, dir, err)
			}
		}
	}
	if len(*calls) != 0 {
		t.Fatalf("a tampered row reached the CLI: %v", *calls)
	}
	for _, dir := range []string{real, other} {
		if _, err := os.Stat(filepath.Join(dir, composeFileName)); err != nil {
			t.Fatalf("the tampered row touched %s: %v", dir, err)
		}
	}
}

func writeComposeDir(t *testing.T, dir string) string {
	t.Helper()
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, composeFileName), []byte(goodCompose), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// CP-9: a custom directory is refused while the default directory holds the
// project's file and no row maps the project.
func TestComposeCustomDirRefusedWhenDefaultDirHasFile(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	m, calls := newComposeAt(t, root)
	db := openComposeDirs(t, root)
	m.dirs = newComposeProjectDirs(db)
	if err := os.MkdirAll(m.defaultDir("shop"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.defaultDir("shop"), composeFileName), []byte(goodCompose), 0o600); err != nil {
		t.Fatal(err)
	}
	custom := filepath.Join(t.TempDir(), "custom")
	_, err := m.SaveProject(ctx, composeSaveOptions{Project: "shop", ProjectDir: custom, Body: goodCompose})
	if dockerctl.CodeOf(err) != protocol.CodeDockerComposeInvalid {
		t.Fatalf("custom save over an existing default file = %v, want compose invalid", err)
	}
	if _, statErr := os.Stat(custom); !os.IsNotExist(statErr) {
		t.Fatalf("the custom directory was created: %v", statErr)
	}
	out, err := m.SaveProject(ctx, composeSaveOptions{Project: "shop", Body: goodCompose})
	if err != nil || out.ProjectDir != m.defaultDir("shop") {
		t.Fatalf("default save = %+v err=%v", out, err)
	}
	if _, err := m.SaveProject(ctx, composeSaveOptions{
		Project: "shop", ProjectDir: custom, Body: goodCompose,
	}); dockerctl.CodeOf(err) != protocol.CodeDockerComposeInvalid {
		t.Fatalf("move after the row exists = %v, want the directory conflict", err)
	}
	if len(*calls) != 0 {
		t.Fatalf("a refused save reached the CLI: %v", *calls)
	}
}

// budgetDockerManager records how much of the action budget the handler gave it.
type budgetDockerManager struct {
	apiDockerManager
	budget time.Duration
}

func (b *budgetDockerManager) Do(ctx context.Context, req protocol.DockerManageRequest) (any, error) {
	if deadline, ok := ctx.Deadline(); ok {
		b.budget = time.Until(deadline)
	}
	b.calls = append(b.calls, req)
	return protocol.DockerComposeSaveResult{Project: req.Project}, nil
}

// CP-10: a save that pulls gets compose.pull's budget; a plain save keeps the
// two-minute one.
func TestAPIComposeSaveWithPullUsesPullBudget(t *testing.T) {
	mgr := &budgetDockerManager{}
	s := newDockerHTTPTestServer(t, mgr)
	save := func(pull bool) time.Duration {
		rec := apiWriteBody(t, s, http.MethodPut, apiPathCompose+"/shop", apiTestToken,
			jsonBytes(t, map[string]any{"yaml": goodCompose, "up": true, "pull": pull}),
			composeJSONHeaders())
		if rec.Code != http.StatusOK {
			t.Fatalf("save pull=%v status = %d (%s)", pull, rec.Code, rec.Body)
		}
		return mgr.budget
	}
	if got := save(true); got < dockerctl.Timeout(protocol.DockerActionComposePull)-5*time.Second {
		t.Fatalf("save+pull budget = %s, want about %s", got, dockerctl.Timeout(protocol.DockerActionComposePull))
	}
	if got := save(false); got > dockerctl.Timeout(protocol.DockerActionComposeSave) {
		t.Fatalf("save budget = %s, want at most %s", got, dockerctl.Timeout(protocol.DockerActionComposeSave))
	}
}

// composeSlowDockerManager answers later than a short server write timeout.
type composeSlowDockerManager struct {
	apiDockerManager
	delay time.Duration
}

func (s *composeSlowDockerManager) Do(_ context.Context, req protocol.DockerManageRequest) (any, error) {
	time.Sleep(s.delay)
	s.calls = append(s.calls, req)
	return protocol.DockerComposeSaveResult{Project: req.Project}, nil
}

// CP-10: the socket write deadline follows that budget, so a long save+pull is
// not cut off at the server's default write timeout.
func TestAPIComposeSaveWithPullOutlivesWriteTimeout(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	s.docker = &composeSlowDockerManager{delay: 600 * time.Millisecond}
	srv := httptest.NewUnstartedServer(s)
	srv.Config.WriteTimeout = 300 * time.Millisecond
	srv.Start()
	defer srv.Close()
	body := jsonBytes(t, map[string]any{"yaml": goodCompose, "up": true, "pull": true})
	req, err := http.NewRequest(http.MethodPut, srv.URL+apiPathCompose+"/shop", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("save+pull answer was cut off by the server write timeout: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

// BC-10: every CLI verb but `down` loads the override file the CLI itself
// would load in the project directory, so a restored port rewrite applies.
func TestComposeRunInLoadsOverrideFile(t *testing.T) {
	ctx := context.Background()
	m, calls := newTestCompose(t)
	if _, err := m.Save(ctx, "shop", goodCompose, false); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(m.root, "shop")
	main := "--file " + filepath.Join(dir, composeFileName)
	override := filepath.Join(dir, "compose.override.yaml")
	if err := os.WriteFile(override, []byte("services:\n  web:\n    ports:\n      - \"8081:80\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	verbs := composeVerbs{
		"save":    func() error { _, err := m.Save(ctx, "shop", goodCompose, true); return err },
		"apply":   func() error { _, err := m.Apply(ctx, "shop"); return err },
		"logs":    func() error { _, err := m.Logs(ctx, "shop", 10); return err },
		"pull":    func() error { _, err := m.Pull(ctx, "shop"); return err },
		"rebuild": func() error { _, err := m.Rebuild(ctx, "shop", "shop"); return err },
		"restart": func() error { _, err := m.Restart(ctx, "shop"); return err },
	}
	for name, call := range verbs {
		*calls = nil
		if err := call(); err != nil {
			t.Fatalf("%s = %v", name, err)
		}
		last := (*calls)[len(*calls)-1]
		if !strings.Contains(last, main+" --file "+override) {
			t.Fatalf("%s argv = %s, want the override after the main file", name, last)
		}
	}
	// Remove is the exception: its down must not load the override, so a
	// service that exists only there is removed with the project.
	*calls = nil
	if _, err := m.Remove(ctx, "shop", "shop", false); err != nil {
		t.Fatal(err)
	}
	if down := (*calls)[len(*calls)-1]; !strings.Contains(down, main) || strings.Contains(down, override) {
		t.Fatalf("down argv = %s, want the main file only", down)
	}
}

// BC-10: the override name is the first one the CLI itself would pick.
func TestComposeOverrideFileFollowsCLIPreference(t *testing.T) {
	dir := t.TempDir()
	if got := composeOverrideFile(dir); got != "" {
		t.Fatalf("override in an empty directory = %q", got)
	}
	// Written from the lowest to the highest preference: each new name must
	// become the one that is loaded.
	for _, name := range []string{
		"docker-compose.override.yaml", "docker-compose.override.yml",
		"compose.override.yaml", "compose.override.yml",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("services: {}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := composeOverrideFile(dir); got != name {
			t.Fatalf("override = %q, want %q", got, name)
		}
	}
	if err := os.Remove(filepath.Join(dir, "compose.override.yml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "compose.override.yml"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := composeOverrideFile(dir); got != "compose.override.yaml" {
		t.Fatalf("a directory named like an override = %q, want compose.override.yaml", got)
	}
}

// BC-10: an override the panel never validated is named in the risk list.
func TestComposeOverrideIsReportedAsRisk(t *testing.T) {
	ctx := context.Background()
	m, _ := newTestCompose(t)
	out, err := m.Save(ctx, "shop", goodCompose, false)
	if err != nil || len(out.Warnings) != 0 {
		t.Fatalf("save without an override = %+v err=%v", out, err)
	}
	if err := os.WriteFile(filepath.Join(m.root, "shop", "compose.override.yaml"),
		[]byte("services:\n  web:\n    privileged: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = m.Save(ctx, "shop", goodCompose, false)
	if err != nil || len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], "compose.override.yaml") {
		t.Fatalf("save with an override = %+v err=%v", out, err)
	}
	stored, err := m.stored(ctx)
	if err != nil || len(stored) != 1 || len(stored[0].Warnings) != 1 ||
		!strings.Contains(stored[0].Warnings[0], "compose.override.yaml") {
		t.Fatalf("stored project = %+v err=%v", stored, err)
	}
}
