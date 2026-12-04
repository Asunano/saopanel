package agentcore

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

// fakeDockerHostRunner answers per fixed argv. Anything else is a test bug, so
// it fails loudly instead of silently returning an empty plan.
type fakeDockerHostRunner struct {
	paths   map[string]string
	outputs map[string]string
	fails   map[string]bool
	calls   [][]string
}

func (f *fakeDockerHostRunner) LookPath(name string) (string, error) {
	if p, ok := f.paths[name]; ok {
		return p, nil
	}
	return "", exec.ErrNotFound
}

func (f *fakeDockerHostRunner) Run(_ context.Context, _ []string, name string,
	args ...string) ([]byte, []byte, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	// The installer runs the resolved path; the fake keys on the base name so a
	// table entry stays one line.
	key := filepath.Base(name) + " " + strings.Join(args, " ")
	out, ok := f.outputs[key]
	if !ok {
		return nil, nil, errors.New("unexpected command: " + key)
	}
	if f.fails[key] {
		return []byte(out), nil, errors.New("exit status 100")
	}
	return []byte(out), nil, nil
}

func aptRunner() *fakeDockerHostRunner {
	return &fakeDockerHostRunner{
		paths: map[string]string{
			"apt-get": "/usr/bin/apt-get", "systemctl": "/usr/bin/systemctl",
			"docker": "/usr/bin/docker", "rc-service": "/sbin/rc-service",
		},
		outputs: map[string]string{
			"apt-get update":                              "Hit:1 stable InRelease",
			"apt-get install -y docker.io":                "Setting up docker.io",
			"apt-get install -y docker-compose-v2":        "Setting up docker-compose-v2",
			"systemctl enable --now docker":               "",
			"docker --version":                            "Docker version 29.10.1, build abc",
			"docker version --format {{.Server.Version}}": "29.10.1",
			"docker compose version --short":              "2.40.1",
		},
	}
}

func TestDockerHostPlanMatchesDistribution(t *testing.T) {
	cases := []struct {
		pm    string
		first string
		last  string
	}{
		{"apt-get", "apt-get update", "systemctl enable --now docker"},
		{"dnf", "dnf install -y docker", "systemctl enable --now docker"},
		{"apk", "apk add --no-cache docker", "systemctl enable --now docker"},
		{"pacman", "pacman -Sy --noconfirm docker", "systemctl enable --now docker"},
		{"zypper", "zypper --non-interactive install docker", "systemctl enable --now docker"},
	}
	for _, tc := range cases {
		d := newDockerInstaller("/var/run/docker.sock")
		d.runner = &fakeDockerHostRunner{paths: map[string]string{
			tc.pm: "/usr/bin/" + tc.pm, "systemctl": "/usr/bin/systemctl",
		}}
		steps, err := d.plan()
		if err != nil {
			t.Fatalf("%s: %v", tc.pm, err)
		}
		if got := strings.Join(steps[0].Argv, " "); got != tc.first {
			t.Fatalf("%s first = %q, want %q", tc.pm, got, tc.first)
		}
		if got := strings.Join(steps[len(steps)-1].Argv, " "); got != tc.last {
			t.Fatalf("%s last = %q, want %q", tc.pm, got, tc.last)
		}
	}
	d := newDockerInstaller("/run/x.sock")
	d.runner = &fakeDockerHostRunner{paths: map[string]string{}}
	if _, err := d.plan(); err == nil || !strings.Contains(err.Error(), "不支持的发行版") {
		t.Fatalf("unknown distro = %v", err)
	}
}

func TestDockerHostStatusReportsProbe(t *testing.T) {
	runner := aptRunner()
	d := newDockerInstaller("/run/no-such.sock")
	d.runner = runner
	status := d.Status(context.Background())
	if !status.Installed || status.ClientVersion != "Docker version 29.10.1, build abc" ||
		status.ServerVersion != "29.10.1" || status.ComposeVersion != "2.40.1" {
		t.Fatalf("status = %+v", status)
	}
	if status.PackageManager != "apt-get" || status.Init != "systemd" {
		t.Fatalf("detection = %s/%s", status.PackageManager, status.Init)
	}
	if status.SocketPresent || status.DaemonRunning {
		t.Fatalf("missing socket must not look alive: %+v", status)
	}
	if status.Install != nil {
		t.Fatalf("install state must be absent before any run: %+v", status.Install)
	}
}

func TestDockerInstallRequiresConfirmAndOneRun(t *testing.T) {
	d := newDockerInstaller("/run/x.sock")
	d.runner = aptRunner()
	if _, err := d.Start(context.Background(), "install"); err == nil ||
		!strings.Contains(err.Error(), "安装 Docker") {
		t.Fatalf("wrong confirm = %v", err)
	}
	d.runs = true
	if _, err := d.Start(context.Background(), dockerConfirmToken); err == nil ||
		!strings.Contains(err.Error(), "运行") {
		t.Fatalf("second run = %v", err)
	}
}

// An already working daemon must not be reinstalled: that would restart every
// container on the host.
func TestDockerInstallRefusesWorkingDaemon(t *testing.T) {
	socket := "/var/run/docker.sock"
	if !socketExists(socket) || !dialSocket(context.Background(), socket) {
		t.Skip("no live docker socket on this host")
	}
	runner := aptRunner()
	d := newDockerInstaller(socket)
	d.runner = runner
	if _, err := d.Start(context.Background(), dockerConfirmToken); err == nil ||
		!strings.Contains(err.Error(), "无需重复安装") {
		t.Fatalf("install on a working host = %v", err)
	}
	for _, call := range runner.calls {
		if strings.HasPrefix(call[0], "apt-get") {
			t.Fatalf("package manager must not run: %v", call)
		}
	}
}

func TestDockerInstallRunsPlanAndStopsOnFailure(t *testing.T) {
	runner := aptRunner()
	runner.fails = map[string]bool{"apt-get install -y docker.io": true}
	d := newDockerInstaller("/run/x.sock")
	d.runner = runner
	if _, err := d.Start(context.Background(), dockerConfirmToken); err != nil {
		t.Fatal(err)
	}
	status := waitInstall(t, d)
	if !status.Install.Failed || status.Install.Running {
		t.Fatalf("install = %+v", status.Install)
	}
	if !strings.Contains(status.Install.Error, "安装 docker.io") {
		t.Fatalf("error = %q", status.Install.Error)
	}
	if status.Install.Steps[0].State != protocol.DockerStepDone ||
		status.Install.Steps[1].State != protocol.DockerStepFailed {
		t.Fatalf("steps = %+v", status.Install.Steps)
	}
	if last := status.Install.Steps[len(status.Install.Steps)-1]; last.State != protocol.DockerStepPending {
		t.Fatalf("later steps must stay pending: %+v", status.Install.Steps)
	}
}

func TestDockerInstallOptionalStepIsSkipped(t *testing.T) {
	runner := aptRunner()
	runner.fails = map[string]bool{"apt-get install -y docker-compose-v2": true}
	d := newDockerInstaller("/run/x.sock")
	d.runner = runner
	if _, err := d.Start(context.Background(), dockerConfirmToken); err != nil {
		t.Fatal(err)
	}
	status := waitInstall(t, d)
	if status.Install.Failed {
		t.Fatalf("optional failure must not fail the install: %+v", status.Install)
	}
	states := make([]string, 0, len(status.Install.Steps))
	for _, step := range status.Install.Steps {
		states = append(states, step.State)
	}
	want := []string{protocol.DockerStepDone, protocol.DockerStepDone,
		protocol.DockerStepSkipped, protocol.DockerStepDone}
	if strings.Join(states, ",") != strings.Join(want, ",") {
		t.Fatalf("states = %v, want %v", states, want)
	}
}

func waitInstall(t *testing.T, d *dockerInstaller) protocol.DockerHostStatus {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		status := d.Status(context.Background())
		if status.Install != nil && !status.Install.Running {
			return status
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("install did not finish")
	return protocol.DockerHostStatus{}
}
