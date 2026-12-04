package agentcore

//lint:allow-exec Docker installation runs the host package manager and the init
// system with a fixed argv chosen from the detected distribution. The panel
// sends no path and no argument: it can only ask "install Docker" and read the
// plan the agent already had. Probing runs docker/systemctl --version.

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"saopanel/internal/core/rt"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// The two refusals are coded so the panel can map them to HTTP 422/409 without
// string matching.
var (
	errDockerHostConfirm = dockerctl.Coded(protocol.CodeDockerConfirmInvalid, "请输入“安装 Docker”确认")
	errDockerHostBusy    = dockerctl.Coded(protocol.CodeDockerConflict, "已经有一个 Docker 安装任务在运行")
	errDockerHostPresent = dockerctl.Coded(protocol.CodeDockerConflict, "Docker 已安装并在运行，无需重复安装")
)

const (
	dockerStepOutputLimit = 2048
	dockerStepTimeout     = 15 * time.Minute
	dockerProbeTimeout    = 3 * time.Second
	dockerSocketProbe     = 2 * time.Second
)

// dockerConfirmToken is the exact phrase the panel must send before the agent
// touches the package manager. It is checked here as well, so a panel bug
// cannot start an install with an empty body.
const dockerConfirmToken = "安装 Docker"

// dockerHostRunner is the process seam. Tests replace it with a fake plan.
type dockerHostRunner interface {
	LookPath(name string) (string, error)
	Run(ctx context.Context, env []string, name string, args ...string) (stdout, stderr []byte, err error)
}

type execDockerHostRunner struct{}

func (execDockerHostRunner) LookPath(name string) (string, error) { return exec.LookPath(name) }

func (execDockerHostRunner) Run(ctx context.Context, env []string, name string,
	args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	var stdout, stderr cappedBuffer
	stdout.limit, stderr.limit = runtimeOutputLimit, runtimeOutputLimit
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

// dockerStep is one fixed command. Optional steps may fail without failing the
// install: not every distribution packages a compose plugin under the same name.
type dockerStep struct {
	Title    string
	Argv     []string
	Env      []string
	Optional bool
}

// dockerInstaller owns the host probe and the one install allowed at a time.
type dockerInstaller struct {
	runner dockerHostRunner
	socket string
	now    func() time.Time

	mu    sync.Mutex
	state protocol.DockerInstallState
	runs  bool
}

func newDockerInstaller(socket string) *dockerInstaller {
	return &dockerInstaller{runner: execDockerHostRunner{}, socket: socket, now: time.Now}
}

// Status answers the host card: what is installed, what is running, and how the
// last install went.
func (d *dockerInstaller) Status(ctx context.Context) protocol.DockerHostStatus {
	out := protocol.DockerHostStatus{
		Socket:         d.socket,
		Init:           d.initSystem(),
		PackageManager: d.packageManager(),
	}
	out.SocketPresent = socketExists(d.socket)
	out.DaemonRunning = dialSocket(ctx, d.socket)
	out.ClientVersion = d.version(ctx, "docker", "--version")
	out.ServerVersion = d.version(ctx, "docker", "version", "--format", "{{.Server.Version}}")
	out.ComposeVersion = d.version(ctx, "docker", "compose", "version", "--short")
	out.Installed = out.ClientVersion != ""
	d.mu.Lock()
	if d.state.Running || len(d.state.Steps) > 0 {
		state := d.state
		state.Steps = append([]protocol.DockerInstallStep{}, d.state.Steps...)
		out.Install = &state
	}
	d.mu.Unlock()
	return out
}

// Start validates the request and launches the plan in the background. The
// returned status is the initial one (all steps pending).
func (d *dockerInstaller) Start(ctx context.Context, confirm string) (protocol.DockerHostStatus, error) {
	if strings.TrimSpace(confirm) != dockerConfirmToken {
		return protocol.DockerHostStatus{}, errDockerHostConfirm
	}
	// Reinstalling a working daemon would restart every container on the host.
	// A stopped daemon is different: that is what the install path is for.
	if status := d.Status(ctx); status.Installed && status.DaemonRunning {
		return status, errDockerHostPresent
	}
	steps, err := d.plan()
	if err != nil {
		return protocol.DockerHostStatus{}, err
	}
	d.mu.Lock()
	if d.runs {
		d.mu.Unlock()
		return d.Status(ctx), errDockerHostBusy
	}
	d.runs = true
	d.state = protocol.DockerInstallState{Running: true, StartedAt: d.now().Unix()}
	for _, step := range steps {
		d.state.Steps = append(d.state.Steps, protocol.DockerInstallStep{
			Title: step.Title, State: protocol.DockerStepPending,
		})
	}
	d.mu.Unlock()

	rt.Go("docker.install", func(context.Context) { d.run(steps) })
	return d.Status(ctx), nil
}

// run executes the plan in order. It deliberately does not take the request
// context: an install must survive the HTTP response that started it.
func (d *dockerInstaller) run(steps []dockerStep) {
	defer func() {
		d.mu.Lock()
		d.runs = false
		d.state.Running = false
		d.state.FinishedAt = d.now().Unix()
		d.mu.Unlock()
	}()
	for i, step := range steps {
		d.mark(i, protocol.DockerStepRunning, "")
		ctx, cancel := context.WithTimeout(context.Background(), dockerStepTimeout)
		stdout, stderr, err := d.runner.Run(ctx, step.Env, step.Argv[0], step.Argv[1:]...)
		cancel()
		output := dockerStepOutput(stdout, stderr)
		switch {
		case err == nil:
			d.mark(i, protocol.DockerStepDone, output)
		case step.Optional:
			d.mark(i, protocol.DockerStepSkipped, output)
		default:
			d.mark(i, protocol.DockerStepFailed, output)
			d.mu.Lock()
			d.state.Failed = true
			d.state.Error = fmt.Sprintf("%s：%v", step.Title, err)
			d.mu.Unlock()
			return
		}
	}
}

func (d *dockerInstaller) mark(index int, state, output string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if index >= 0 && index < len(d.state.Steps) {
		d.state.Steps[index].State = state
		if output != "" {
			d.state.Steps[index].Output = output
		}
	}
}

// plan picks the steps for this distribution. An unknown package manager is an
// error with the list we do support: guessing would half-install a machine.
func (d *dockerInstaller) plan() ([]dockerStep, error) {
	switch d.packageManager() {
	case "apt-get":
		return append(aptSteps(), d.serviceSteps()...), nil
	case "dnf", "yum":
		return append(rpmSteps(), d.serviceSteps()...), nil
	case "apk":
		return append(apkSteps(), d.serviceSteps()...), nil
	case "pacman":
		return append(pacmanSteps(), d.serviceSteps()...), nil
	case "zypper":
		return append(zypperSteps(), d.serviceSteps()...), nil
	default:
		return nil, fmt.Errorf("不支持的发行版：没有找到 apt-get/dnf/yum/apk/pacman/zypper")
	}
}

func (d *dockerInstaller) serviceSteps() []dockerStep {
	switch d.initSystem() {
	case "systemd":
		return []dockerStep{{
			Title: "启用并启动 docker 服务",
			Argv:  []string{"systemctl", "enable", "--now", "docker"},
		}}
	case "openrc":
		return []dockerStep{
			{Title: "开机启用 docker", Argv: []string{"rc-update", "add", "docker", "default"}},
			{Title: "启动 docker 服务", Argv: []string{"service", "docker", "start"}},
		}
	default:
		return []dockerStep{{
			Title: "启动 docker 服务", Argv: []string{"service", "docker", "start"}, Optional: true,
		}}
	}
}

func aptSteps() []dockerStep {
	env := []string{"DEBIAN_FRONTEND=noninteractive"}
	return []dockerStep{
		{Title: "更新软件源", Argv: []string{"apt-get", "update"}, Env: env},
		{Title: "安装 docker.io", Argv: []string{"apt-get", "install", "-y", "docker.io"}, Env: env},
		{Title: "安装 compose 插件（可选）",
			Argv: []string{"apt-get", "install", "-y", "docker-compose-v2"}, Env: env, Optional: true},
	}
}

func rpmSteps() []dockerStep {
	return []dockerStep{
		{Title: "安装 docker", Argv: []string{"dnf", "install", "-y", "docker"}},
		{Title: "安装 compose 插件（可选）", Argv: []string{"dnf", "install", "-y", "docker-compose-plugin"}, Optional: true},
	}
}

func apkSteps() []dockerStep {
	return []dockerStep{
		{Title: "安装 docker", Argv: []string{"apk", "add", "--no-cache", "docker"}},
		{Title: "安装 compose 插件（可选）", Argv: []string{"apk", "add", "--no-cache", "docker-cli-compose"}, Optional: true},
	}
}

func pacmanSteps() []dockerStep {
	return []dockerStep{
		{Title: "安装 docker", Argv: []string{"pacman", "-Sy", "--noconfirm", "docker"}},
		{Title: "安装 compose 插件（可选）", Argv: []string{"pacman", "-S", "--noconfirm", "docker-compose"}, Optional: true},
	}
}

func zypperSteps() []dockerStep {
	return []dockerStep{
		{Title: "安装 docker", Argv: []string{"zypper", "--non-interactive", "install", "docker"}},
		{Title: "安装 compose 插件（可选）", Argv: []string{"zypper", "--non-interactive", "install", "docker-compose"}, Optional: true},
	}
}

func (d *dockerInstaller) packageManager() string {
	for _, name := range []string{"apt-get", "dnf", "yum", "apk", "pacman", "zypper"} {
		if _, err := d.runner.LookPath(name); err == nil {
			return name
		}
	}
	return ""
}

func (d *dockerInstaller) initSystem() string {
	if _, err := d.runner.LookPath("systemctl"); err == nil {
		return "systemd"
	}
	if _, err := d.runner.LookPath("rc-service"); err == nil {
		return "openrc"
	}
	return "none"
}

// version returns the first non-empty output line, or "" when the binary is
// missing. A failed call (no daemon) is not an install failure.
func (d *dockerInstaller) version(ctx context.Context, name string, args ...string) string {
	path, err := d.runner.LookPath(name)
	if err != nil {
		return ""
	}
	runCtx, cancel := context.WithTimeout(ctx, dockerProbeTimeout)
	defer cancel()
	stdout, stderr, err := d.runner.Run(runCtx, nil, path, args...)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(stdout)+string(stderr), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

func dockerStepOutput(stdout, stderr []byte) string {
	out := strings.TrimSpace(string(stdout) + "\n" + string(stderr))
	if len(out) > dockerStepOutputLimit {
		out = "…" + out[len(out)-dockerStepOutputLimit:]
	}
	return out
}

func socketExists(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode()&os.ModeSocket != 0
}

// dialSocket proves the daemon answers on the unix socket. A stale socket file
// exists but refuses connections, which is exactly the difference the page shows.
func dialSocket(ctx context.Context, path string) bool {
	if path == "" {
		return false
	}
	conn, err := net.DialTimeout("unix", filepath.Clean(path), dockerSocketProbe)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return ctx.Err() == nil
}
