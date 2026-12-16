package agentcore

// Regression tests for the 2026-12-13 compose audit, part one: what the panel
// accepts and reports (CP-3, CP-4, CP-6, CP-7). The directory and budget half
// (CP-8, CP-9, CP-10, BC-10) lives in docker_compose_audit_regression_dirs_test.go.
// Each test names the behaviour the audit found missing.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// composeVerbs is every file-level verb of one project, as one error each.
type composeVerbs map[string]func() error

func projectVerbs(ctx context.Context, m *composeManager, project string) composeVerbs {
	return composeVerbs{
		"file":    func() error { _, err := m.File(ctx, project); return err },
		"apply":   func() error { _, err := m.Apply(ctx, project); return err },
		"logs":    func() error { _, err := m.Logs(ctx, project, 10); return err },
		"pull":    func() error { _, err := m.Pull(ctx, project); return err },
		"rebuild": func() error { _, err := m.Rebuild(ctx, project, project); return err },
		"restart": func() error { _, err := m.Restart(ctx, project); return err },
		"backup":  func() error { _, err := m.Backup(ctx, project); return err },
		"remove":  func() error { _, err := m.Remove(ctx, project, project, false); return err },
	}
}

// CP-3: a project name the compose CLI rejects is refused before anything is
// written, and an existing directory with such a name answers 422 on every
// file verb instead of a CLI error.
func TestComposeProjectNameMustMatchCLIGrammar(t *testing.T) {
	ctx := context.Background()
	m, calls := newTestCompose(t)
	for _, name := range []string{"Shop", "my.proj", "shop.", "_shop", "-shop"} {
		if _, err := m.Save(ctx, name, goodCompose, false); dockerctl.CodeOf(err) != protocol.CodeDockerComposeInvalid {
			t.Fatalf("project name %q accepted: %v", name, err)
		}
		if _, err := os.Stat(filepath.Join(m.root, name)); !os.IsNotExist(err) {
			t.Fatalf("project name %q left a directory", name)
		}
	}
	if len(*calls) != 0 {
		t.Fatalf("a refused name reached the CLI: %v", *calls)
	}
	for _, name := range []string{"shop", "my_app", "my-proj", "1shop"} {
		if _, err := m.Save(ctx, name, goodCompose, false); err != nil {
			t.Fatalf("project name %q refused: %v", name, err)
		}
	}

	bad := filepath.Join(m.root, "My.Proj")
	if err := os.Mkdir(bad, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bad, composeFileName), []byte(goodCompose), 0o600); err != nil {
		t.Fatal(err)
	}
	*calls = nil
	for name, call := range projectVerbs(ctx, m, "My.Proj") {
		if name == "remove" {
			continue // the one verb that still works: see the next test
		}
		if err := call(); dockerctl.CodeOf(err) != protocol.CodeDockerComposeInvalid {
			t.Fatalf("%s on a name the CLI rejects = %v, want compose invalid", name, err)
		}
	}
	if len(*calls) != 0 {
		t.Fatalf("a refused name reached the CLI: %v", *calls)
	}
}

// CP-3 (B): Remove is the one verb that still works for a name the CLI
// rejects: it runs no command and deletes only the panel's files and mapping.
func TestComposeRemoveSkipsDownForCLIHostileName(t *testing.T) {
	ctx := context.Background()
	m, calls := newTestCompose(t)
	db := openComposeDirs(t, m.layout.Root())
	m.dirs = newComposeProjectDirs(db)
	const bad = "My.Proj"
	dir := m.defaultDir(bad)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, composeFileName), []byte(goodCompose), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.dirs.Upsert(ctx, composeProjectRecord{
		Project: bad, Dir: dir, Source: sourceDirDefault,
	}); err != nil {
		t.Fatal(err)
	}
	for name, call := range projectVerbs(ctx, m, bad) {
		if name == "remove" {
			continue
		}
		if err := call(); dockerctl.CodeOf(err) != protocol.CodeDockerComposeInvalid {
			t.Fatalf("%s on a name the CLI rejects = %v, want compose invalid", name, err)
		}
	}
	out, err := m.Remove(ctx, bad, bad, true)
	if err != nil || !out.Removed {
		t.Fatalf("remove = %+v err=%v", out, err)
	}
	if !strings.Contains(out.Output, "已跳过 compose down（项目名不符合 CLI 语法）") {
		t.Fatalf("remove output = %q, want the skipped-down note", out.Output)
	}
	if out.RemovedVolumes {
		t.Fatalf("remove reported volumes as removed without down: %+v", out)
	}
	if len(*calls) != 0 {
		t.Fatalf("remove called the CLI: %v", *calls)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("project directory survived: %v", err)
	}
	if _, found, err := m.lookup(ctx, bad); err != nil || found {
		t.Fatalf("mapping survived: found=%v err=%v", found, err)
	}
	if err := assertOrdinaryRemove(m, calls); err != nil {
		t.Fatal(err)
	}
}

// assertOrdinaryRemove is the other half: a name the CLI accepts still runs
// down and reports the volume switch as asked.
func assertOrdinaryRemove(m *composeManager, calls *[]string) error {
	ctx := context.Background()
	if _, err := m.Save(ctx, "shop", goodCompose, false); err != nil {
		return err
	}
	out, err := m.Remove(ctx, "shop", "shop", true)
	if err != nil || !out.Removed || !out.RemovedVolumes || out.Output != "ok" {
		return fmt.Errorf("ordinary remove = %+v err=%v", out, err)
	}
	if len(*calls) != 1 || !strings.HasSuffix((*calls)[0], "down --remove-orphans --volumes") {
		return fmt.Errorf("ordinary remove argv = %v", *calls)
	}
	return nil
}

// CP-4: logs of a project the panel does not store are a 404, not a CLI error.
func TestComposeLogsNeedsStoredFile(t *testing.T) {
	ctx := context.Background()
	m, calls := newTestCompose(t)
	if _, err := m.Logs(ctx, "discovered", 200); dockerctl.CodeOf(err) != protocol.CodeDockerComposeNotFound {
		t.Fatalf("logs without a stored file = %v, want compose not found", err)
	}
	if len(*calls) != 0 {
		t.Fatalf("logs without a stored file reached the CLI: %v", *calls)
	}
	if _, err := m.Save(ctx, "shop", goodCompose, false); err != nil {
		t.Fatal(err)
	}
	out, err := m.Logs(ctx, "shop", 50)
	if err != nil || out.Project != "shop" || out.Logs != "ok" {
		t.Fatalf("logs = %+v err=%v", out, err)
	}
}

// CP-6: every YAML document is validated, because the CLI merges them all.
func TestComposeMultiDocumentIsFullyValidated(t *testing.T) {
	ctx := context.Background()
	m, calls := newTestCompose(t)
	escape := "services:\n  a:\n    image: x\n---\nservices:\n  b:\n    image: x\n" +
		"    volumes:\n      - ../../etc:/hostetc\n"
	if _, err := m.Save(ctx, "multi", escape, false); err == nil ||
		!strings.Contains(err.Error(), "被拒绝的配置") {
		t.Fatalf("second document traversal = %v, want the compose policy error", err)
	}
	out, err := m.Save(ctx, "multi",
		"services:\n  a:\n    image: x\n---\nservices:\n  b:\n    image: x\n    privileged: true\n", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Services) != 2 || out.Services[0] != "a" || out.Services[1] != "b" {
		t.Fatalf("services = %v, want both documents", out.Services)
	}
	if len(out.Warnings) != 1 || out.Warnings[0] != "服务 b: privileged（容器获得接近宿主 root 的权限）" {
		t.Fatalf("warnings = %v", out.Warnings)
	}
	out, err = m.Save(ctx, "multi",
		"services:\n  a:\n    image: x\n---\nservices:\n  a:\n    image: y\n    network_mode: host\n", false)
	if err != nil || len(out.Services) != 1 || len(out.Warnings) != 1 ||
		!strings.Contains(out.Warnings[0], "network_mode=host") {
		t.Fatalf("service defined twice = %+v err=%v", out, err)
	}
	broken := "services:\n  a:\n    image: x\n---\nservices: [\n"
	if _, err := m.Save(ctx, "multi", broken, false); dockerctl.CodeOf(err) != protocol.CodeDockerComposeInvalid {
		t.Fatalf("invalid second document = %v", err)
	}
	if len(*calls) != 0 {
		t.Fatalf("a save-only multi-document file reached the CLI: %v", *calls)
	}
}

// CP-6: a setting whose value comes from another file or from the environment
// is reported, and `on` is a boolean the CLI accepts.
func TestComposeOpaqueSettingsAreWarned(t *testing.T) {
	const varDetail = "取值含环境变量 ${…}，展开后的实际值面板无法校验"
	cases := []struct{ name, body, want string }{
		{"extends file", "services:\n  a:\n    extends:\n      file: ../sub/base.yml\n      service: base\n",
			"服务 a: extends.file（../sub/base.yml 中的服务配置未经面板校验）"},
		{"include", "include:\n  - path: ../sub/base.yml\nservices:\n  a:\n    image: x\n",
			"顶层 include（引用其他 compose 文件，其中的服务与挂载未经面板校验）"},
		{"env privileged", "services:\n  a:\n    image: x\n    privileged: ${PRIV}\n",
			"服务 a: privileged（" + varDetail + "）"},
		{"env socket", "services:\n  a:\n    image: x\n    volumes:\n" +
			"      - \"${SOCK:-/var/run/docker.sock}:/var/run/docker.sock\"\n",
			"服务 a: volumes（" + varDetail + "）"},
		{"on", "services:\n  a:\n    image: x\n    privileged: on\n",
			"服务 a: privileged（容器获得接近宿主 root 的权限）"},
	}
	for _, tc := range cases {
		services, warnings, err := validateComposeFile(tc.body, composePolicy{projectDir: "/srv/proj"})
		if err != nil || len(services) != 1 {
			t.Fatalf("%s: services=%v err=%v", tc.name, services, err)
		}
		if len(warnings) != 1 || warnings[0] != tc.want {
			t.Fatalf("%s: warnings = %v, want %q", tc.name, warnings, tc.want)
		}
	}
	// An extends that names a service of the same file adds nothing: that
	// service is validated under its own name.
	sameFile := "services:\n  a:\n    extends:\n      service: b\n  b:\n    image: x\n    privileged: true\n"
	_, warnings, err := validateComposeFile(sameFile, composePolicy{projectDir: "/srv/proj"})
	if err != nil || len(warnings) != 1 || !strings.Contains(warnings[0], "服务 b: privileged") {
		t.Fatalf("same-file extends warnings = %v err=%v", warnings, err)
	}
}

// CP-7: a CLI the budget killed is a timeout; a CLI that failed on its own is
// still a compose error.
func TestComposeTimeoutIsReportedAsTimeout(t *testing.T) {
	ctx := context.Background()
	m, _ := newTestCompose(t)
	m.runCmd = func(ctx context.Context, _ string, _ []string) ([]byte, []byte, error) {
		<-ctx.Done()
		return []byte("partial output"), nil, ctx.Err()
	}
	if _, err := m.Save(ctx, "shop", goodCompose, false); err != nil {
		t.Fatal(err)
	}
	budget, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := m.Apply(budget, "shop"); dockerctl.CodeOf(err) != protocol.CodeDockerTimeout {
		t.Fatalf("apply after the budget = %v, want docker_timeout", err)
	}
	if _, err := m.Pull(budget, "shop"); dockerctl.CodeOf(err) != protocol.CodeDockerTimeout {
		t.Fatalf("pull after the budget = %v, want docker_timeout", err)
	}

	m2, _ := newActionCompose(t, "up")
	saveForActions(t, m2)
	if _, err := m2.Apply(ctx, "shop"); dockerctl.CodeOf(err) != protocol.CodeDockerError {
		t.Fatalf("failed apply = %v, want docker_error", err)
	}
}
