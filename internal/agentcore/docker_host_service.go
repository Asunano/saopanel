package agentcore

//lint:allow-exec Starting, stopping or restarting Docker runs the host init
//lint:allow-exec system with a fixed argv derived from the detected init system.
//lint:allow-exec The panel only sends one of three verbs and the matching typed
//lint:allow-exec confirmation; no unit name, flag or command line crosses the
//lint:allow-exec link.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

const (
	dockerServiceName = "docker"
	// dockerServiceSocketUnit is systemd's socket activation for the daemon. It
	// outlives `systemctl stop docker` and starts the daemon again on the next
	// connection, so a stop has to take it down as well.
	dockerServiceSocketUnit = "docker.socket"
	// The typed confirmation is bound to the verb: a panel bug that swaps the
	// word with the action is refused before the init system runs.
	dockerServiceStartConfirm   = "START DOCKER"
	dockerServiceStopConfirm    = "STOP DOCKER"
	dockerServiceRestartConfirm = "RESTART DOCKER"

	dockerServiceStartWait   = 30 * time.Second
	dockerServiceStopWait    = 30 * time.Second
	dockerServicePollPeriod  = 250 * time.Millisecond
	dockerServiceRunTimeout  = 90 * time.Second
	dockerServiceStopTimeout = 60 * time.Second
	// dockerServiceStatusTimeout bounds one unit-state query.
	dockerServiceStatusTimeout = 5 * time.Second
)

// dockerServiceConfirm is the exact phrase for one verb; ok is false for an
// unknown verb.
func dockerServiceConfirm(verb string) (string, bool) {
	switch verb {
	case "start":
		return dockerServiceStartConfirm, true
	case "stop":
		return dockerServiceStopConfirm, true
	case "restart":
		return dockerServiceRestartConfirm, true
	default:
		return "", false
	}
}

// dockerServiceArgv builds the one fixed command line for an init system. It is
// shared with the mirror write, which has to restart the daemon after editing
// daemon.json; keeping one builder means the two paths cannot drift.
func dockerServiceArgv(init, verb string) ([]string, bool) {
	switch init {
	case "systemd":
		return []string{"systemctl", verb, dockerServiceName}, true
	case "openrc":
		return []string{"rc-service", dockerServiceName, verb}, true
	case "sysv":
		return []string{"service", dockerServiceName, verb}, true
	default:
		return nil, false
	}
}

// dockerServiceStatusArgv is the unit-state query of one init system. Every
// command answers exit 0 only while the unit is running.
func dockerServiceStatusArgv(init string) ([]string, bool) {
	switch init {
	case "systemd":
		return []string{"systemctl", "is-active", dockerServiceName}, true
	case "openrc":
		return []string{"rc-service", dockerServiceName, "status"}, true
	case "sysv":
		return []string{"service", dockerServiceName, "status"}, true
	default:
		return nil, false
	}
}

// Service runs one service verb and reads the unit state before and after. The
// answer reports what actually happened instead of repeating the command's
// exit code: a start that returns success but leaves an inactive unit is
// Verified=false, which is the fact the operator needs.
func (d *dockerInstaller) Service(ctx context.Context, verb, confirm string) (protocol.DockerServiceResult, error) {
	verb = strings.ToLower(strings.TrimSpace(verb))
	want, ok := dockerServiceConfirm(verb)
	if !ok {
		return protocol.DockerServiceResult{}, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"服务操作只允许 start/stop/restart")
	}
	if strings.TrimSpace(confirm) != want {
		return protocol.DockerServiceResult{}, dockerctl.Coded(protocol.CodeDockerConfirmInvalid,
			"请输入“"+want+"”确认")
	}
	if err := d.requireRoot(); err != nil {
		return protocol.DockerServiceResult{}, err
	}
	init := d.initSystem()
	argv, ok := dockerServiceArgv(init, verb)
	if !ok {
		return protocol.DockerServiceResult{}, dockerctl.Coded(protocol.CodeDockerUnsupported,
			"没有识别到受支持的 init 系统，请在宿主机手动执行 systemctl "+verb+" docker")
	}
	if err := d.beginHostOp(); err != nil {
		return protocol.DockerServiceResult{}, err
	}
	defer d.endHostOp()

	result := protocol.DockerServiceResult{
		Action: verb, Service: dockerServiceName, Init: init,
		PreviousRunning: d.unitActive(ctx, init), At: d.now(),
	}
	output, err := d.runServiceCommand(ctx, init, verb, argv)
	result.Output = output
	if err != nil {
		result.Running = d.unitActive(ctx, init)
		return result, err
	}
	running, verified := d.waitDaemon(ctx, init, verb != "stop")
	if verified && init == "systemd" && verb == "stop" &&
		d.unitRunning(ctx, []string{"systemctl", "is-active", dockerServiceSocketUnit}) {
		// The socket unit still listens: the next connection starts the daemon.
		verified = false
	}
	result.Running, result.Verified = running, verified
	return result, nil
}

// runServiceCommand runs the fixed command line and, for a systemd stop, the
// socket unit after it. A host without docker.socket answers "not loaded",
// which is the one failure that is not a failure.
func (d *dockerInstaller) runServiceCommand(ctx context.Context, init, verb string,
	argv []string) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, dockerServiceRunBudget(verb))
	defer cancel()
	stdout, stderr, err := d.runner.Run(runCtx, nil, argv[0], argv[1:]...)
	output := dockerStepOutput(stdout, stderr)
	if err != nil {
		return output, fmt.Errorf("%s Docker 服务失败：%v（%s）", verb, err, output)
	}
	if init != "systemd" || verb != "stop" {
		return output, nil
	}
	out, errOut, sockErr := d.runner.Run(runCtx, nil, "systemctl", "stop", dockerServiceSocketUnit)
	socketOutput := dockerStepOutput(out, errOut)
	if sockErr != nil && !strings.Contains(strings.ToLower(socketOutput), "not loaded") {
		return strings.TrimSpace(output + "\n" + socketOutput),
			fmt.Errorf("停止 %s 失败：%v（%s）", dockerServiceSocketUnit, sockErr, socketOutput)
	}
	return strings.TrimSpace(output + "\n" + socketOutput), nil
}

// dockerServiceRunBudget bounds the init command itself: a stop may wait out
// the daemon's SIGTERM grace, a start waits for the unit job.
func dockerServiceRunBudget(verb string) time.Duration {
	if verb == "stop" {
		return dockerServiceStopTimeout
	}
	return dockerServiceRunTimeout
}

// unitRunning asks the init system whether one unit is running. It never dials
// the Docker socket: on a socket-activated host a connect would start the
// daemon the operator just stopped.
func (d *dockerInstaller) unitRunning(ctx context.Context, argv []string) bool {
	if d.probe != nil {
		return d.probe(ctx)
	}
	runCtx, cancel := context.WithTimeout(ctx, dockerServiceStatusTimeout)
	defer cancel()
	_, _, err := d.runner.Run(runCtx, nil, argv[0], argv[1:]...)
	return err == nil
}

// unitActive is the daemon unit's state under one init system. An init system
// without a status command falls back to the socket, the only evidence left.
func (d *dockerInstaller) unitActive(ctx context.Context, init string) bool {
	argv, ok := dockerServiceStatusArgv(init)
	if !ok {
		return dialSocket(ctx, d.socket)
	}
	return d.unitRunning(ctx, argv)
}

// waitDaemon polls the unit state until it reaches the expected value or the
// documented wait budget expires.
func (d *dockerInstaller) waitDaemon(ctx context.Context, init string,
	wantRunning bool) (running, verified bool) {
	budget := dockerServiceStartWait
	if !wantRunning {
		budget = dockerServiceStopWait
	}
	return d.waitDaemonBudget(ctx, init, wantRunning, budget)
}

// waitDaemonBudget is waitDaemon with an explicit budget. The second answer is
// whether the expectation was met; a command that reported success but did not
// change the unit stays visible.
func (d *dockerInstaller) waitDaemonBudget(ctx context.Context, init string, wantRunning bool,
	budget time.Duration) (running, verified bool) {
	// A test shortens the wait; production keeps the documented budget.
	if d.serviceWait > 0 {
		budget = d.serviceWait
	}
	deadline := time.Now().Add(budget)
	for {
		running = d.unitActive(ctx, init)
		if running == wantRunning {
			return running, true
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return running, false
		}
		select {
		case <-ctx.Done():
			return running, false
		case <-time.After(dockerServicePollPeriod):
		}
	}
}
