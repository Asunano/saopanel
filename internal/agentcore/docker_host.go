package agentcore

//lint:allow-exec Docker installation runs the host package manager and the init
// system with a fixed argv chosen from the detected distribution. The panel
// sends no path and no argument: it can only ask "install Docker" and read the
// plan the agent already had. Probing runs docker/systemctl --version.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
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
// Apply steps are the agent's own file work (daemon.json); they never take an
// argv from the panel.
type dockerStep struct {
	Title    string
	Argv     []string
	Env      []string
	Optional bool
	Apply    func(context.Context) (string, error)
}

// dockerEngineInfoer is the daemon sample the host card adds when the socket
// answers. *dockerctl.Client implements it; tests can leave it nil.
type dockerEngineInfoer interface {
	EngineInfo(context.Context) (protocol.DockerEngineInfo, error)
}

// dockerInstaller owns the host probe and the one install allowed at a time.
type dockerInstaller struct {
	runner dockerHostRunner
	socket string
	now    func() time.Time
	// daemonPath is /etc/docker/daemon.json in production. Tests point it at a
	// temporary file so mirror writes never touch the host.
	daemonPath string
	// dataDir is /var/lib/docker in production: the data root a keep_data=false
	// uninstall removes when daemon.json names none. Tests point it elsewhere.
	dataDir  string
	euid     func() int
	info     dockerEngineInfoer
	cliPaths []string
	// probe is the unit-state seam for the service lifecycle. Tests set it so
	// no init system is required; nil asks the detected one.
	probe func(context.Context) bool
	// serviceWait shortens waitDaemon in tests; zero keeps the production
	// start/stop budgets.
	serviceWait time.Duration
	// verifyWait shortens the `docker info` retry budget of a mirror write in
	// tests; zero keeps the production budget.
	verifyWait time.Duration

	mu    sync.Mutex
	state protocol.DockerInstallState
	runs  bool
}

// dockerCLIPaths are the binaries a package remove can leave behind. They are
// the only CLI paths the uninstall deletes.
var dockerCLIPaths = []string{
	"/usr/bin/docker", "/usr/local/bin/docker",
	"/usr/bin/docker-compose", "/usr/local/bin/docker-compose",
}

func newDockerInstaller(socket string) *dockerInstaller {
	return &dockerInstaller{
		runner: execDockerHostRunner{}, socket: socket, now: time.Now,
		daemonPath: dockerctl.DefaultDaemonConfig, euid: currentEUID,
		dataDir:  dockerDataDir,
		cliPaths: append([]string{}, dockerCLIPaths...),
	}
}

// Status answers the host card: what is installed, what is running, and how the
// last install went.
func (d *dockerInstaller) Status(ctx context.Context) protocol.DockerHostStatus {
	out := protocol.DockerHostStatus{
		Socket:         d.socket,
		Init:           d.initSystem(),
		PackageManager: d.packageManager(),
		DaemonConfig:   d.daemonPath,
	}
	out.SocketPresent = socketExists(d.socket)
	out.DaemonRunning = dialSocket(ctx, d.socket)
	out.ClientVersion = d.version(ctx, "docker", "--version")
	out.ServerVersion = d.version(ctx, "docker", "version", "--format", "{{.Server.Version}}")
	out.ComposeVersion = d.version(ctx, "docker", "compose", "version", "--short")
	out.Installed = out.ClientVersion != ""
	// The service lifecycle is separate from "the CLI exists": a host may have
	// the unit but a stopped daemon. ServiceManaged is false when no supported
	// init system answered, and the page then shows a CLI hint instead.
	out.ServiceName = dockerServiceName
	out.ServiceManaged = out.Init != "" && out.Init != "none"
	out.CanControl = out.ServiceManaged && out.Installed
	out.ServiceState = "stopped"
	if out.DaemonRunning {
		out.ServiceState = "running"
	}
	d.readMirrorStatus(&out)
	d.readEngineStatus(ctx, &out)
	d.mu.Lock()
	if d.state.Running || len(d.state.Steps) > 0 {
		state := d.state
		state.Steps = append([]protocol.DockerInstallStep{}, d.state.Steps...)
		out.Install = &state
	}
	d.mu.Unlock()
	return out
}

// readEngineStatus adds the daemon's own info while it answers. A missing
// daemon is already reported by DaemonRunning, so an info failure only fills
// EngineError: the host card still shows what the probe found.
func (d *dockerInstaller) readEngineStatus(ctx context.Context, out *protocol.DockerHostStatus) {
	if !out.DaemonRunning || d.info == nil {
		return
	}
	infoCtx, cancel := context.WithTimeout(ctx, dockerEngineInfoTimeout)
	defer cancel()
	info, err := d.info.EngineInfo(infoCtx)
	if err != nil {
		out.EngineError = err.Error()
		return
	}
	out.Engine = &info
	out.APIVersion = info.APIVersion
	out.StorageDriver = info.StorageDriver
	out.RootDir = info.RootDir
	out.Containers = info.Containers
	out.ContainersRunning = info.ContainersRunning
	out.Images = info.Images
	out.Volumes = info.Volumes
	out.Networks = info.Networks
	out.SystemDF = info.SystemDF
	out.SystemDFError = info.SystemDFError
}

// Start validates the request and launches the plan in the background. The
// returned status is the initial one (all steps pending).
func (d *dockerInstaller) Start(ctx context.Context, confirm string) (protocol.DockerHostStatus, error) {
	return d.StartWithMirror(ctx, confirm, nil)
}

// StartWithMirror is Start plus the optional registry config the panel sends
// with the install. The file is written between the packages and the service
// start, so the daemon's first start already uses the mirrors.
func (d *dockerInstaller) StartWithMirror(ctx context.Context, confirm string,
	mirror *protocol.DockerMirrorConfig) (protocol.DockerHostStatus, error) {
	if strings.TrimSpace(confirm) != dockerConfirmToken {
		return protocol.DockerHostStatus{}, errDockerHostConfirm
	}
	// The plan runs the host package manager and the init system, so it is a
	// root-only action whether or not it also writes daemon.json.
	if err := d.requireRoot(); err != nil {
		return protocol.DockerHostStatus{}, err
	}
	if mirror != nil {
		cfg := *mirror
		if err := dockerctl.NormalizeMirrorConfig(&cfg); err != nil {
			return protocol.DockerHostStatus{}, err
		}
		mirror = &cfg
	}
	// Reinstalling a working daemon would restart every container on the host.
	// A stopped daemon is different: that is what the install path is for.
	if status := d.Status(ctx); status.Installed && status.DaemonRunning {
		return status, errDockerHostPresent
	}
	steps, err := d.planWithMirror(mirror)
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
	failed, message := d.execute(context.Background(), steps, d.mark)
	if failed {
		d.mu.Lock()
		d.state.Failed = true
		d.state.Error = message
		d.mu.Unlock()
	}
}

// execute runs one fixed plan and reports the first required failure. mark is
// the step observer: install writes into its shared state, uninstall collects a
// local slice.
func (d *dockerInstaller) execute(ctx context.Context, steps []dockerStep,
	mark func(int, string, string)) (bool, string) {
	for i, step := range steps {
		mark(i, protocol.DockerStepRunning, "")
		output, err := d.runStep(ctx, step)
		switch {
		case err == nil:
			mark(i, protocol.DockerStepDone, output)
		case step.Optional:
			mark(i, protocol.DockerStepSkipped, output)
		default:
			mark(i, protocol.DockerStepFailed, output)
			return true, fmt.Sprintf("%s：%v", step.Title, err)
		}
	}
	return false, ""
}

// runStep is one command or one agent-side file operation. The command gets a
// budget of its own so a hung package manager cannot hold the plan forever.
func (d *dockerInstaller) runStep(ctx context.Context, step dockerStep) (string, error) {
	if step.Apply != nil {
		return step.Apply(ctx)
	}
	runCtx, cancel := context.WithTimeout(ctx, dockerStepTimeout)
	defer cancel()
	stdout, stderr, err := d.runner.Run(runCtx, step.Env, step.Argv[0], step.Argv[1:]...)
	return dockerStepOutput(stdout, stderr), err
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
// error with the list we do support: guessing would half-install a machine. The
// daemon.json step sits between the packages and the service start, so a host
// whose operator configured a registry mirror never starts Docker with the
// default Hub-only configuration.
