package agentcore

// Docker Engine uninstall (P9-3). It is a separate operator action, not the
// container/image remove: stop containers, disable the service, purge the
// packages, delete the CLI and optionally remove the data root. Package
// failure starts the service again and leaves the data alone.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

const (
	// dockerUninstallConfirm is the phrase the page must repeat. It is checked
	// in the agent as well, so a panel bug cannot start an uninstall with an
	// empty body.
	dockerUninstallConfirm = "UNINSTALL DOCKER"
	dockerUninstallTimeout = 5 * time.Minute
	dockerDataDir          = "/var/lib/docker"
	dockerStopChunk        = 25
)

var errDockerUninstallConfirm = dockerctl.Coded(protocol.CodeDockerConfirmInvalid,
	"请输入“UNINSTALL DOCKER”确认")

// uninstallProgress collects the effects a step produced, so the result can
// report what actually happened instead of only which step ran.
type uninstallProgress struct {
	stopped     int
	cliRemoved  []string
	dataRemoved bool
}

// Uninstall runs the plan synchronously: the page waits for the answer and the
// approval token is bound to exactly this request. The request context is
// replaced by a fixed background budget, because a package purge killed halfway
// through leaves the host in a worse state than a slow answer.
func (d *dockerInstaller) Uninstall(ctx context.Context,
	confirm string, keepData bool) (protocol.DockerUninstallResult, error) {
	if strings.TrimSpace(confirm) != dockerUninstallConfirm {
		return protocol.DockerUninstallResult{}, errDockerUninstallConfirm
	}
	if err := d.requireRoot(); err != nil {
		return protocol.DockerUninstallResult{}, err
	}
	if err := d.beginHostOp(); err != nil {
		return protocol.DockerUninstallResult{}, err
	}
	defer d.endHostOp()

	progress := &uninstallProgress{}
	steps := d.uninstallSteps(keepData, progress)
	states := make([]protocol.DockerInstallStep, len(steps))
	for i, step := range steps {
		states[i] = protocol.DockerInstallStep{Title: step.Title, State: protocol.DockerStepPending}
	}
	runCtx, cancel := context.WithTimeout(context.Background(), dockerUninstallTimeout)
	defer cancel()
	failed, message := d.execute(runCtx, steps, func(i int, state, output string) {
		states[i].State = state
		if output != "" {
			states[i].Output = output
		}
	})
	result := protocol.DockerUninstallResult{
		KeepData: keepData, Failed: failed, Error: message,
		Packages: uninstallPackageNames(d.packageManager()),
		Steps:    states, StoppedContainers: progress.stopped,
		CLIRemoved: progress.cliRemoved,
	}
	if failed {
		result.RolledBack = d.rollbackStart() == nil
	} else {
		result.DataRemoved = progress.dataRemoved
	}
	result.Installed = d.dockerInstalled(context.Background())
	return result, nil
}

// uninstallSteps builds the fixed plan: containers, service, packages, CLI and
// the optional data directory (docker_host_data_root.go decides which
// directory that is). Every service/container step is optional so a host whose
// daemon is already dead can still purge the packages.
func (d *dockerInstaller) uninstallSteps(keepData bool, progress *uninstallProgress) []dockerStep {
	steps := []dockerStep{{
		Title: "停止所有容器", Optional: true,
		Apply: func(ctx context.Context) (string, error) {
			count, output, err := d.stopAllContainers(ctx)
			if err == nil {
				progress.stopped = count
			}
			return output, err
		},
	}}
	steps = append(steps, d.serviceStopSteps()...)
	steps = append(steps, uninstallPackageSteps(d.packageManager())...)
	steps = append(steps, dockerStep{
		Title: "删除 Docker CLI",
		Apply: func(context.Context) (string, error) {
			return d.removeCLI(progress)
		},
	})
	if !keepData {
		steps = append(steps, dockerStep{
			Title: "删除 Docker 数据目录",
			Apply: func(ctx context.Context) (string, error) {
				return d.removeDataDir(ctx, progress)
			},
		})
	}
	return steps
}

func (d *dockerInstaller) stopAllContainers(ctx context.Context) (int, string, error) {
	if _, err := d.runner.LookPath("docker"); err != nil {
		return 0, "docker 未安装，跳过", nil
	}
	stdout, stderr, err := d.runner.Run(ctx, nil, "docker", "ps", "-aq")
	if err != nil {
		return 0, dockerStepOutput(stdout, stderr), err
	}
	ids := dockerContainerIDs(string(stdout))
	if len(ids) == 0 {
		return 0, "没有运行中的容器", nil
	}
	for start := 0; start < len(ids); start += dockerStopChunk {
		end := start + dockerStopChunk
		if end > len(ids) {
			end = len(ids)
		}
		args := append([]string{"stop"}, ids[start:end]...)
		if _, stderr, err := d.runner.Run(ctx, nil, "docker", args...); err != nil {
			return start, dockerStepOutput(nil, stderr), err
		}
	}
	return len(ids), "已停止 " + strconv.Itoa(len(ids)) + " 个容器", nil
}

// dockerContainerIDs keeps only plausible short/long ids: the values come from
// the daemon, but a fixed argv still must not carry an unexpected token.
func dockerContainerIDs(raw string) []string {
	out := make([]string, 0, 16)
	for _, line := range strings.Split(raw, "\n") {
		id := strings.TrimSpace(line)
		if len(id) < 12 || len(id) > 64 {
			continue
		}
		ok := true
		for _, r := range id {
			if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, id)
		}
	}
	return out
}

func (d *dockerInstaller) serviceStopSteps() []dockerStep {
	switch d.initSystem() {
	case "systemd":
		return []dockerStep{{
			Title: "停止并禁用 docker.socket 与 docker 服务", Optional: true,
			Argv: []string{"systemctl", "disable", "--now", "docker.socket", "docker"},
		}}
	case "openrc":
		return []dockerStep{
			{Title: "取消 docker 开机启动", Optional: true,
				Argv: []string{"rc-update", "del", "docker", "default"}},
			{Title: "停止 docker 服务", Optional: true,
				Argv: []string{"rc-service", "docker", "stop"}},
		}
	default:
		return []dockerStep{{
			Title: "停止 docker 服务", Optional: true,
			Argv: []string{"service", "docker", "stop"},
		}}
	}
}

// uninstallPackageSteps returns the purge plan. Only the main package is
// required; the compose package may not exist on this distribution, so its
// removal is optional.
func uninstallPackageSteps(pm string) []dockerStep {
	env := []string{"DEBIAN_FRONTEND=noninteractive"}
	switch pm {
	case "apt-get":
		return []dockerStep{
			{Title: "卸载 docker.io", Argv: []string{"apt-get", "purge", "-y", "docker.io"}, Env: env},
			{Title: "卸载 compose 插件（可选）", Optional: true,
				Argv: []string{"apt-get", "purge", "-y", "docker-compose-v2", "docker-compose"}, Env: env},
		}
	case "dnf", "yum":
		return []dockerStep{
			{Title: "卸载 docker", Argv: []string{pm, "remove", "-y", "docker"}},
			{Title: "卸载 compose 插件（可选）", Optional: true,
				Argv: []string{pm, "remove", "-y", "docker-compose-plugin"}},
		}
	case "apk":
		return []dockerStep{
			{Title: "卸载 docker", Argv: []string{"apk", "del", "docker"}},
			{Title: "卸载 compose 插件（可选）", Optional: true,
				Argv: []string{"apk", "del", "docker-cli-compose"}},
		}
	case "pacman":
		return []dockerStep{
			{Title: "卸载 docker", Argv: []string{"pacman", "-Rns", "--noconfirm", "docker"}},
			{Title: "卸载 compose 插件（可选）", Optional: true,
				Argv: []string{"pacman", "-Rns", "--noconfirm", "docker-compose"}},
		}
	case "zypper":
		return []dockerStep{
			{Title: "卸载 docker", Argv: []string{"zypper", "--non-interactive", "remove", "docker"}},
			{Title: "卸载 compose 插件（可选）", Optional: true,
				Argv: []string{"zypper", "--non-interactive", "remove", "docker-compose"}},
		}
	default:
		return []dockerStep{{
			Title: "卸载 Docker 软件包",
			Apply: func(context.Context) (string, error) {
				return "", errors.New("没有识别到受支持的包管理器")
			},
		}}
	}
}

func uninstallPackageNames(pm string) []string {
	switch pm {
	case "apt-get":
		return []string{"docker.io"}
	case "dnf", "yum":
		return []string{"docker"}
	case "apk":
		return []string{"docker"}
	case "pacman":
		return []string{"docker"}
	case "zypper":
		return []string{"docker"}
	default:
		return nil
	}
}

// removeCLI deletes only the fixed binary paths a package manager may leave
// behind. A missing file is success: the point is that the CLI is gone.
func (d *dockerInstaller) removeCLI(progress *uninstallProgress) (string, error) {
	var removed []string
	var failures []string
	for _, path := range d.cliPaths {
		clean := filepath.Clean(path)
		if err := os.Remove(clean); err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				failures = append(failures, clean+": "+err.Error())
			}
			continue
		}
		removed = append(removed, clean)
	}
	progress.cliRemoved = removed
	output := "没有残留的 Docker CLI"
	if len(removed) > 0 {
		output = "已删除 " + strings.Join(removed, ", ")
	}
	if len(failures) > 0 {
		return output, errors.New("删除 CLI 失败：" + strings.Join(failures, "；"))
	}
	return output, nil
}

// rollbackStart is the package-failure rollback: bring the service back up so
// the host is not left with a stopped daemon and a half-removed package. The
// packages themselves are not reinstalled.
func (d *dockerInstaller) rollbackStart() error {
	ctx, cancel := context.WithTimeout(context.Background(), dockerRestartTimeout)
	defer cancel()
	commands := [][]string{{"service", "docker", "start"}}
	switch d.initSystem() {
	case "systemd":
		// enable restores the socket activation the uninstall disabled.
		commands = [][]string{{"systemctl", "enable", "--now", "docker.socket", "docker"}}
	case "openrc":
		commands = [][]string{
			{"rc-update", "add", "docker", "default"},
			{"rc-service", "docker", "start"},
		}
	}
	for _, argv := range commands {
		if _, _, err := d.runner.Run(ctx, nil, argv[0], argv[1:]...); err != nil {
			return err
		}
	}
	return nil
}
