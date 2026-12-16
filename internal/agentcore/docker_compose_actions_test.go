package agentcore

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/approvaltoken"
	"saopanel/pkg/protocol"
)

// newActionCompose builds a manager whose CLI is captured. failOn, when set,
// makes the command containing that word fail; the runner records every call
// first, so "pull failed and up did not run" is observable.
func newActionCompose(t *testing.T, failOn string) (*composeManager, *[]string) {
	t.Helper()
	m, calls := newTestCompose(t)
	base := m.runCmd
	m.runCmd = func(ctx context.Context, name string, args []string) ([]byte, []byte, error) {
		if failOn != "" && strings.Contains(strings.Join(args, " "), failOn) {
			*calls = append(*calls, name+" "+strings.Join(args, " "))
			return []byte("pull failed"), nil, errors.New("exit status 1")
		}
		return base(ctx, name, args)
	}
	return m, calls
}

func saveForActions(t *testing.T, m *composeManager) {
	t.Helper()
	if _, err := m.Save(context.Background(), "shop", goodCompose, false); err != nil {
		t.Fatal(err)
	}
}

func TestComposePullRunsUpOnlyAfterPullSucceeds(t *testing.T) {
	m, calls := newActionCompose(t, "")
	saveForActions(t, m)
	out, err := m.Pull(context.Background(), "shop")
	if err != nil {
		t.Fatal(err)
	}
	if !out.Pulled || !out.Started || len(*calls) != 2 {
		t.Fatalf("pull = %+v calls = %v", out, *calls)
	}
	if !strings.HasSuffix((*calls)[0], " pull") ||
		!strings.HasSuffix((*calls)[1], "up -d --remove-orphans") {
		t.Fatalf("arg order = %v", *calls)
	}
}

func TestComposePullFailureNeverRunsUp(t *testing.T) {
	m, calls := newActionCompose(t, "pull")
	saveForActions(t, m)
	_, err := m.Pull(context.Background(), "shop")
	if err == nil || !strings.Contains(err.Error(), "pull") {
		t.Fatalf("err = %v", err)
	}
	if len(*calls) != 1 || !strings.HasSuffix((*calls)[0], " pull") {
		t.Fatalf("up ran after a failed pull: %v", *calls)
	}
}

func TestComposeRebuildNeedsProjectConfirm(t *testing.T) {
	m, calls := newActionCompose(t, "")
	saveForActions(t, m)
	if _, err := m.Rebuild(context.Background(), "shop", "other"); dockerctl.CodeOf(err) != protocol.CodeDockerConfirmInvalid {
		t.Fatalf("confirm = %v", err)
	}
	if len(*calls) != 0 {
		t.Fatalf("wrong confirm ran the CLI: %v", *calls)
	}
	out, err := m.Rebuild(context.Background(), "shop", "shop")
	if err != nil {
		t.Fatal(err)
	}
	if !out.Started || len(out.Recreated) != 1 || out.Recreated[0] != "web" {
		t.Fatalf("rebuild = %+v", out)
	}
	if len(*calls) != 1 ||
		!strings.HasSuffix((*calls)[0], "up -d --force-recreate --remove-orphans") {
		t.Fatalf("argv = %v", *calls)
	}
}

func TestComposeRestartKeepsContainers(t *testing.T) {
	m, calls := newActionCompose(t, "")
	saveForActions(t, m)
	out, err := m.Restart(context.Background(), "shop")
	if err != nil || !out.Started {
		t.Fatalf("restart = %+v err=%v", out, err)
	}
	if len(*calls) != 1 || !strings.HasSuffix((*calls)[0], " restart") {
		t.Fatalf("argv = %v", *calls)
	}
}

func TestComposeBackupWritesOwnCopy(t *testing.T) {
	root := t.TempDir()
	m, _ := newComposeAt(t, root)
	saveForActions(t, m)
	dir := filepath.Join(m.root, "shop")
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := m.Backup(context.Background(), "shop")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.Path, filepath.Join(root, "docker", "backups", "compose", "shop")) {
		t.Fatalf("backup path = %s", out.Path)
	}
	if len(out.Files) != 2 || out.Bytes == 0 {
		t.Fatalf("backup = %+v", out)
	}
	info, err := os.Stat(filepath.Join(out.Path, ".env"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("env mode = %v err=%v", info.Mode().Perm(), err)
	}
	raw, _ := os.ReadFile(filepath.Join(out.Path, "compose.yaml"))
	if string(raw) != goodCompose {
		t.Fatalf("compose copy = %q", raw)
	}
	// A second click gets a new directory, never an overwrite.
	second, err := m.Backup(context.Background(), "shop")
	if err != nil || second.Path == out.Path {
		t.Fatalf("second backup = %+v err=%v", second, err)
	}
}

func TestComposeBackupLimitIsEightMiB(t *testing.T) {
	if composeBackupLimit != 8<<20 {
		t.Fatalf("composeBackupLimit = %d, want %d (8 MiB)", composeBackupLimit, 8<<20)
	}
	if composeBackupLimitText != "8 MiB" {
		t.Fatalf("composeBackupLimitText = %q, want %q", composeBackupLimitText, "8 MiB")
	}
}

// TestComposeBackupAllowsOverEightKiB is R2's regression: a 10 KiB .env is a
// normal project, but the old 8 KiB constant refused it while the error text
// promised 8 MiB.
func TestComposeBackupAllowsOverEightKiB(t *testing.T) {
	m, _ := newComposeAt(t, t.TempDir())
	saveForActions(t, m)
	env := []byte(strings.Repeat("SECRET=1\n", 1024)) // exactly 10 KiB
	if len(env) <= 8<<10 {
		t.Fatalf("fixture is only %d bytes", len(env))
	}
	if err := os.WriteFile(filepath.Join(m.root, "shop", ".env"), env, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := m.Backup(context.Background(), "shop")
	if err != nil {
		t.Fatalf("backup of a 10 KiB project = %v", err)
	}
	if want := int64(len(goodCompose) + len(env)); out.Bytes != want {
		t.Fatalf("backup bytes = %d, want %d", out.Bytes, want)
	}
}

// TestComposeBackupBoundary pins both oversize checks and their text: the
// running total refuses limit+1, and one file above the limit is refused before
// it is read. The messages must name the same 8 MiB the constant enforces.
func TestComposeBackupBoundary(t *testing.T) {
	m, _ := newComposeAt(t, t.TempDir())
	saveForActions(t, m)
	envPath := filepath.Join(m.root, "shop", ".env")
	fill := composeBackupLimit - len(goodCompose)
	if err := os.WriteFile(envPath, make([]byte, fill), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := m.Backup(context.Background(), "shop")
	if err != nil {
		t.Fatalf("backup exactly at the bound = %v", err)
	}
	if out.Bytes != int64(composeBackupLimit) {
		t.Fatalf("backup bytes = %d, want the %d-byte bound", out.Bytes, composeBackupLimit)
	}
	if err := os.WriteFile(envPath, make([]byte, fill+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Backup(context.Background(), "shop"); err == nil || err.Error() != "compose 备份超过 8 MiB" {
		t.Fatalf("one byte over the total = %v", err)
	}
	if err := os.WriteFile(envPath, make([]byte, composeBackupLimit+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Backup(context.Background(), "shop"); err == nil || err.Error() != "备份源超过 8 MiB" {
		t.Fatalf("one file over the bound = %v", err)
	}
}

func TestComposeActionsNeedStoredFile(t *testing.T) {
	m, _ := newTestCompose(t)
	for _, fn := range []func() error{
		func() error { _, err := m.Pull(context.Background(), "missing"); return err },
		func() error { _, err := m.Restart(context.Background(), "missing"); return err },
		func() error { _, err := m.Backup(context.Background(), "missing"); return err },
	} {
		if err := fn(); dockerctl.CodeOf(err) != protocol.CodeDockerComposeNotFound {
			t.Fatalf("missing project = %v", err)
		}
	}
}

func TestAPIComposeRebuildConfirmAndRoutes(t *testing.T) {
	if toolRisk(apiToolDockerComposeRebuild) != apiApprovalRiskDestructive {
		t.Fatalf("rebuild risk = %q", toolRisk(apiToolDockerComposeRebuild))
	}
	fx := newApprovalFixture(t)
	mgr := &apiDockerManager{data: protocol.DockerComposeSaveResult{Project: "shop", Started: true}}
	fx.s.docker = mgr
	path := apiPathCompose + "/shop/rebuild"
	// A wrong confirmation is refused before the token is spent.
	body := []byte(`{}`)
	token := fx.mint(t, apiToolDockerComposeRebuild, http.MethodPost,
		path+"?confirm=other", body, func(c *approvaltoken.Claims) {
			c.Risk = apiApprovalRiskDestructive
		})
	wantAPIError(t, fx.do(t, http.MethodPost, path+"?confirm=other", body, token),
		http.StatusUnprocessableEntity, "args_invalid")
	if len(mgr.calls) != 0 || fx.consumedCount(t) != 0 {
		t.Fatalf("bad confirm reached backend or consumed a token")
	}
	token = fx.mint(t, apiToolDockerComposeRebuild, http.MethodPost,
		path+"?confirm=shop", body, func(c *approvaltoken.Claims) {
			c.Risk = apiApprovalRiskDestructive
		})
	rec := fx.do(t, http.MethodPost, path+"?confirm=shop", body, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("rebuild = %d (%s)", rec.Code, rec.Body)
	}
	call := dockerCall(t, mgr)
	if call.Action != protocol.DockerActionComposeRebuild || call.Project != "shop" ||
		call.Confirm != "shop" {
		t.Fatalf("call = %+v", call)
	}
}

func TestAPIComposePullRestartBackupAreWrites(t *testing.T) {
	fx := newApprovalFixture(t)
	mgr := &apiDockerManager{data: protocol.DockerComposeSaveResult{Project: "shop", Started: true}}
	fx.s.docker = mgr
	for _, tc := range []struct {
		verb   string
		action string
	}{
		{"pull", protocol.DockerActionComposePull},
		{"restart", protocol.DockerActionComposeRestart},
		{"backup", protocol.DockerActionComposeBackup},
	} {
		path := apiPathCompose + "/shop/" + tc.verb
		token := fx.mint(t, apiToolDockerCompose, http.MethodPost, path, []byte(`{}`), nil)
		rec := fx.do(t, http.MethodPost, path, []byte(`{}`), token)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d (%s)", tc.verb, rec.Code, rec.Body)
		}
		call := dockerCall(t, mgr)
		if call.Action != tc.action {
			t.Fatalf("%s action = %q", tc.verb, call.Action)
		}
	}
	if toolRisk(apiToolDockerCompose) != apiApprovalRiskWrite {
		t.Fatalf("compose write risk = %q", toolRisk(apiToolDockerCompose))
	}
}

func TestComposeEnvSaveReadAndPermissions(t *testing.T) {
	m, _ := newTestCompose(t)
	env := "TZ=Asia/Shanghai\n# comment\n\nDB_PASSWORD=s3cret\n"
	out, err := m.SaveWithEnv(context.Background(), "shop", goodCompose, env, false)
	if err != nil || out.Started {
		t.Fatalf("save = %+v err=%v", out, err)
	}
	path := filepath.Join(m.root, "shop", ".env")
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("env mode = %v err=%v", info.Mode().Perm(), err)
	}
	file, err := m.File(context.Background(), "shop")
	if err != nil || file.Env != env || file.EnvBytes == 0 || file.EnvPath != path {
		t.Fatalf("file = %+v err=%v", file, err)
	}
	// A second save keeps exactly one backup and the new body.
	second, err := m.SaveWithEnv(context.Background(), "shop", goodCompose, "TZ=UTC\n", false)
	if err != nil || second.Project != "shop" {
		t.Fatal(err)
	}
	backup, err := os.ReadFile(filepath.Join(m.root, "shop", ".env.bak"))
	if err != nil || string(backup) != env {
		t.Fatalf("backup = %q err=%v", backup, err)
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != "TZ=UTC\n" {
		t.Fatalf("env = %q", raw)
	}
}

func TestComposeEnvRefusesInvalidAndOversize(t *testing.T) {
	m, _ := newTestCompose(t)
	cases := []string{
		"NOPE\n",
		"=empty\n",
		"BAD KEY=1\n",
		strings.Repeat("A=1\n", 20_000),
	}
	for _, env := range cases {
		if _, err := m.SaveWithEnv(context.Background(), "shop", goodCompose, env, false); dockerctl.CodeOf(err) != protocol.CodeDockerComposeInvalid {
			t.Fatalf("env %q accepted: %v", env[:min(len(env), 20)], err)
		}
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
