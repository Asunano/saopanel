package agentcore

// The fixed install plan, distribution detection and the small probe helpers.
// They are split from docker_host.go because the installer grew a status half
// (engine info, mirror status) and the architecture budget counts the file, not
// the responsibility.

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"saopanel/pkg/protocol"
)

func (d *dockerInstaller) plan() ([]dockerStep, error) {
	return d.planWithMirror(nil)
}

// planWithMirror is plan with the install-time mirror config. A nil config
// still validates an existing daemon.json, which is the "saved before install"
// flow.
func (d *dockerInstaller) planWithMirror(mirror *protocol.DockerMirrorConfig) ([]dockerStep, error) {
	var steps []dockerStep
	switch d.packageManager() {
	case "apt-get":
		steps = aptSteps()
	case "dnf", "yum":
		steps = rpmSteps()
	case "apk":
		steps = apkSteps()
	case "pacman":
		steps = pacmanSteps()
	case "zypper":
		steps = zypperSteps()
	default:
		return nil, fmt.Errorf("不支持的发行版：没有找到 apt-get/dnf/yum/apk/pacman/zypper")
	}
	steps = append(steps, d.configStep(mirror))
	return append(steps, d.serviceSteps(mirror != nil)...), nil
}

// configStep writes the install-time mirror (or validates the file the settings
// page already wrote) before the daemon starts. A broken file fails the plan
// here instead of producing a service that cannot start.
func (d *dockerInstaller) configStep(mirror *protocol.DockerMirrorConfig) dockerStep {
	return dockerStep{
		Title: "写入 Docker 镜像源配置（daemon.json）",
		Apply: func(context.Context) (string, error) {
			return d.prepareDaemonConfig(mirror)
		},
	}
}

// serviceSteps brings the daemon up. restart is true when the plan just wrote
// daemon.json: a package postinst may already have started the daemon with the
// old file, and `enable --now` on a running unit would leave it unmirrored.
// A restart starts an inactive unit as well, so it replaces the start.
func (d *dockerInstaller) serviceSteps(restart bool) []dockerStep {
	verb, title := "start", "启动 docker 服务"
	if restart {
		verb, title = "restart", "重启 docker 服务以应用镜像源"
	}
	switch d.initSystem() {
	case "systemd":
		if restart {
			return []dockerStep{
				{Title: "启用 docker 服务", Argv: []string{"systemctl", "enable", "docker"}},
				{Title: title, Argv: []string{"systemctl", "restart", "docker"}},
			}
		}
		return []dockerStep{{
			Title: "启用并启动 docker 服务",
			Argv:  []string{"systemctl", "enable", "--now", "docker"},
		}}
	case "openrc":
		return []dockerStep{
			{Title: "开机启用 docker", Argv: []string{"rc-update", "add", "docker", "default"}},
			{Title: title, Argv: []string{"service", "docker", verb}},
		}
	default:
		return []dockerStep{{
			Title: title, Argv: []string{"service", "docker", verb}, Optional: true,
		}}
	}
}

// aptSteps installs apparmor next to docker.io: Debian/Ubuntu do not pull it in,
// and without the parser every container dies on "docker-default profile could
// not be loaded" even though the install itself succeeded.
func aptSteps() []dockerStep {
	env := []string{"DEBIAN_FRONTEND=noninteractive"}
	return []dockerStep{
		{Title: "更新软件源", Argv: []string{"apt-get", "update"}, Env: env},
		{Title: "安装 docker.io 与 apparmor",
			Argv: []string{"apt-get", "install", "-y", "docker.io", "apparmor"}, Env: env},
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
