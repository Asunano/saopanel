package agentcore

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

func uninstallRunner() *fakeDockerHostRunner {
	return &fakeDockerHostRunner{
		paths: map[string]string{
			"apt-get": "/usr/bin/apt-get", "systemctl": "/usr/bin/systemctl",
			"docker": "/usr/bin/docker", "rm": "/bin/rm",
		},
		outputs: map[string]string{
			"docker ps -aq":                                "abc123def456\nffff12345678\n",
			"docker stop abc123def456 ffff12345678":        "",
			"systemctl disable --now docker.socket docker": "",
			"apt-get purge -y docker.io":                   "Removing docker.io",
			"systemctl enable --now docker.socket docker":  "",
			"docker --version":                             "Docker version 29.10.1, build abc",
			"docker version --format {{.Server.Version}}":  "29.10.1",
			"docker compose version --short":               "2.40.1",
		},
	}
}

func newUninstallInstaller(t *testing.T, runner *fakeDockerHostRunner) (*dockerInstaller, string) {
	t.Helper()
	d, path := newMirrorInstaller(t, runner)
	cli := filepath.Join(t.TempDir(), "docker")
	if err := os.WriteFile(cli, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	d.cliPaths = []string{cli, filepath.Join(t.TempDir(), "missing-docker")}
	// A default data root that looks like one, so keep_data=false has something
	// to remove without touching the host's real /var/lib/docker.
	d.dataDir = filepath.Join(t.TempDir(), "docker")
	writeDataRoot(t, d.dataDir)
	runner.outputs["rm -rf "+d.dataDir] = ""
	return d, path
}

// writeDataRoot creates a directory that carries a Docker data root's own
// entries.
func writeDataRoot(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "image"), 0o700); err != nil {
		t.Fatal(err)
	}
}

func rmCalls(runner *fakeDockerHostRunner) []string {
	var out []string
	for _, call := range runner.calls {
		if filepath.Base(call[0]) == "rm" {
			out = append(out, strings.Join(call, " "))
		}
	}
	return out
}

func TestDockerUninstallKeepsData(t *testing.T) {
	runner := uninstallRunner()
	d, _ := newUninstallInstaller(t, runner)
	out, err := d.Uninstall(context.Background(), dockerUninstallConfirm, true)
	if err != nil {
		t.Fatal(err)
	}
	if out.Failed || out.Error != "" || out.DataRemoved || !out.KeepData {
		t.Fatalf("result = %+v", out)
	}
	if out.StoppedContainers != 2 {
		t.Fatalf("stopped = %d", out.StoppedContainers)
	}
	if len(out.CLIRemoved) != 1 || len(out.Packages) != 1 || out.Packages[0] != "docker.io" {
		t.Fatalf("result = %+v", out)
	}
	if !out.Installed {
		t.Fatalf("fake still answers docker --version: %+v", out)
	}
	for _, call := range runner.calls {
		if filepath.Base(call[0]) == "rm" {
			t.Fatalf("rm ran while keep_data was true: %v", call)
		}
	}
	if _, err := os.Stat(d.cliPaths[0]); !os.IsNotExist(err) {
		t.Fatalf("CLI not removed: %v", err)
	}
	if states := stepStates(out.Steps); !strings.Contains(states, protocol.DockerStepDone) ||
		strings.Contains(states, protocol.DockerStepFailed) {
		t.Fatalf("steps = %v", states)
	}
}

func TestDockerUninstallRemovesData(t *testing.T) {
	runner := uninstallRunner()
	d, _ := newUninstallInstaller(t, runner)
	out, err := d.Uninstall(context.Background(), dockerUninstallConfirm, false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Failed || !out.DataRemoved || out.KeepData {
		t.Fatalf("result = %+v", out)
	}
	if removed := rmCalls(runner); len(removed) != 1 || removed[0] != "rm -rf "+d.dataDir {
		t.Fatalf("rm calls = %v, want the default data root %s", removed, d.dataDir)
	}
}

func TestDockerUninstallPackageFailureRollsBack(t *testing.T) {
	runner := uninstallRunner()
	runner.fails = map[string]bool{"apt-get purge -y docker.io": true}
	d, _ := newUninstallInstaller(t, runner)
	out, err := d.Uninstall(context.Background(), dockerUninstallConfirm, false)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Failed || !strings.Contains(out.Error, "卸载 docker.io") {
		t.Fatalf("result = %+v", out)
	}
	if !out.RolledBack || out.DataRemoved {
		t.Fatalf("rollback = %+v", out)
	}
	var start bool
	for _, call := range runner.calls {
		if strings.Join(call, " ") == "systemctl enable --now docker.socket docker" {
			start = true
		}
	}
	if !start {
		t.Fatalf("rollback did not start docker: %v", runner.calls)
	}
	if removed := rmCalls(runner); len(removed) != 0 {
		t.Fatalf("data was removed after a package failure: %v", removed)
	}
	if _, err := os.Stat(d.cliPaths[0]); err != nil {
		t.Fatalf("CLI removed after package failure: %v", err)
	}
}

func TestDockerUninstallRequiresConfirmAndRoot(t *testing.T) {
	d, _ := newUninstallInstaller(t, uninstallRunner())
	for _, confirm := range []string{"", "uninstall docker", "UNINSTALL"} {
		if _, err := d.Uninstall(context.Background(), confirm, true); err == nil ||
			dockerctl.CodeOf(err) != protocol.CodeDockerConfirmInvalid {
			t.Fatalf("confirm %q: %v", confirm, err)
		}
	}
	d.euid = func() int { return 1000 }
	if _, err := d.Uninstall(context.Background(), dockerUninstallConfirm, true); err == nil ||
		dockerctl.CodeOf(err) != protocol.CodeDockerRootRequired {
		t.Fatalf("non-root: %v", err)
	}
}

func TestDockerUninstallPackagePlanPerManager(t *testing.T) {
	cases := []struct {
		pm   string
		want string
	}{
		{"apt-get", "apt-get purge -y docker.io"},
		{"dnf", "dnf remove -y docker"},
		{"yum", "yum remove -y docker"},
		{"apk", "apk del docker"},
		{"pacman", "pacman -Rns --noconfirm docker"},
		{"zypper", "zypper --non-interactive remove docker"},
	}
	for _, tc := range cases {
		t.Run(tc.pm, func(t *testing.T) {
			steps := uninstallPackageSteps(tc.pm)
			if len(steps) == 0 || steps[0].Optional ||
				strings.Join(steps[0].Argv, " ") != tc.want {
				t.Fatalf("steps = %+v", steps)
			}
		})
	}
	if steps := uninstallPackageSteps(""); len(steps) != 1 || steps[0].Apply == nil {
		t.Fatalf("unknown manager = %+v", steps)
	}
}

func TestDockerUninstallPlanOrder(t *testing.T) {
	d, _ := newUninstallInstaller(t, uninstallRunner())
	steps := d.uninstallSteps(false, &uninstallProgress{})
	titles := make([]string, 0, len(steps))
	for _, step := range steps {
		titles = append(titles, step.Title)
	}
	joined := strings.Join(titles, " | ")
	stop := strings.Index(joined, "停止所有容器")
	purge := strings.Index(joined, "卸载 docker.io")
	cli := strings.Index(joined, "删除 Docker CLI")
	data := strings.Index(joined, "删除 Docker 数据目录")
	if stop < 0 || purge < 0 || cli < 0 || data < 0 ||
		!(stop < purge && purge < cli && cli < data) {
		t.Fatalf("order = %s", joined)
	}
}

func stepStates(steps []protocol.DockerInstallStep) string {
	states := make([]string, 0, len(steps))
	for _, step := range steps {
		states = append(states, step.State)
	}
	return strings.Join(states, ",")
}

// daemon.json's data-root decides which directory keep_data=false removes.
func TestDockerUninstallRemovesConfiguredDataRoot(t *testing.T) {
	runner := uninstallRunner()
	d, path := newUninstallInstaller(t, runner)
	custom := filepath.Join(t.TempDir(), "data", "docker")
	writeDataRoot(t, custom)
	runner.outputs["rm -rf "+custom] = ""
	if err := os.WriteFile(path, []byte(`{"data-root":"`+custom+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := d.Uninstall(context.Background(), dockerUninstallConfirm, false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Failed || !out.DataRemoved {
		t.Fatalf("result = %+v", out)
	}
	if removed := rmCalls(runner); len(removed) != 1 || removed[0] != "rm -rf "+custom {
		t.Fatalf("rm calls = %v, want %s", removed, custom)
	}
}

// A data-root that cannot be trusted removes nothing: no fallback to the
// default directory, data_removed stays false and the error says why.
func TestDockerUninstallRefusesUnusableDataRoot(t *testing.T) {
	real := filepath.Join(t.TempDir(), "real")
	writeDataRoot(t, real)
	empty := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"root":              `{"data-root":"/"}`,
		"system directory":  `{"data-root":"/var/lib"}`,
		"relative":          `{"data-root":"relative/docker"}`,
		"one level":         `{"data-root":"/data"}`,
		"parent segment":    `{"data-root":"/data/../etc/docker"}`,
		"not a string":      `{"data-root":5}`,
		"empty":             `{"data-root":""}`,
		"unparsable file":   `{"data-root":`,
		"no marker":         `{"data-root":"` + empty + `"}`,
		"missing directory": `{"data-root":"/nonexistent/docker"}`,
		"symlink":           `{"data-root":"` + link + `"}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			runner := uninstallRunner()
			d, path := newUninstallInstaller(t, runner)
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			out, err := d.Uninstall(context.Background(), dockerUninstallConfirm, false)
			if err != nil {
				t.Fatal(err)
			}
			if !out.Failed || out.DataRemoved || !strings.Contains(out.Error, "未删除任何目录") {
				t.Fatalf("result = %+v", out)
			}
			if removed := rmCalls(runner); len(removed) != 0 {
				t.Fatalf("rm ran: %v", removed)
			}
		})
	}
}

// The default directory is Docker's by name, but an empty one is not a data
// root and is left alone.
func TestDockerUninstallRefusesDefaultDirWithoutMarkers(t *testing.T) {
	runner := uninstallRunner()
	d, _ := newUninstallInstaller(t, runner)
	d.dataDir = t.TempDir()
	out, err := d.Uninstall(context.Background(), dockerUninstallConfirm, false)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Failed || out.DataRemoved || !strings.Contains(out.Error, "未删除任何目录") {
		t.Fatalf("result = %+v", out)
	}
	if removed := rmCalls(runner); len(removed) != 0 {
		t.Fatalf("rm ran: %v", removed)
	}
}

// A default directory that was never created is not a failed uninstall.
func TestDockerUninstallMissingDefaultDataDirIsNotAFailure(t *testing.T) {
	runner := uninstallRunner()
	d, _ := newUninstallInstaller(t, runner)
	d.dataDir = filepath.Join(t.TempDir(), "never-created")
	out, err := d.Uninstall(context.Background(), dockerUninstallConfirm, false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Failed || out.DataRemoved {
		t.Fatalf("result = %+v", out)
	}
	if removed := rmCalls(runner); len(removed) != 0 {
		t.Fatalf("rm ran: %v", removed)
	}
	last := out.Steps[len(out.Steps)-1]
	if last.State != protocol.DockerStepDone || !strings.Contains(last.Output, "不存在") {
		t.Fatalf("data step = %+v", last)
	}
}
