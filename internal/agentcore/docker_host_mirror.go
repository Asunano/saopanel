package agentcore

// Registry mirror configuration (P9-3). The panel edits four keys of
// /etc/docker/daemon.json; this file owns the host half: read, merge, backup,
// write, restart, verify and roll back. Validation and the JSON merge are pure
// functions in dockerctl, so the failure paths below can be tested with a
// temporary daemon file and a fake runner.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

const (
	dockerEngineInfoTimeout = 10 * time.Second
	dockerRestartTimeout    = 60 * time.Second
	dockerVerifyTimeout     = 15 * time.Second
	dockerVerifyRetryPeriod = 500 * time.Millisecond
	// dockerMirrorReadyWait bounds the unit-state wait after the restart. It is
	// shorter than the service card's budget so the whole write, including a
	// rollback restart, still fits the panel's 150s.
	dockerMirrorReadyWait = 10 * time.Second
	dockerDaemonBackupSuf = ".saopanel.bak"
)

var (
	errDockerHostRoot   = dockerctl.Coded(protocol.CodeDockerRootRequired, "Docker 主机操作需要 agent 以 root 运行")
	errDockerHostBusyOp = dockerctl.Coded(protocol.CodeDockerConflict, "另一个 Docker 主机操作正在进行")
	// errDockerDaemonNotReady marks a verify that could not reach the daemon.
	// It is a service state, not a mirror verdict, so it never rolls the file
	// back: a second restart would only interrupt the containers again.
	errDockerDaemonNotReady = errors.New("Docker 守护进程没有应答")
)

// mirrorConfigOf projects the closed request fields into the config struct.
func mirrorConfigOf(req protocol.DockerManageRequest) protocol.DockerMirrorConfig {
	cfg := protocol.DockerMirrorConfig{
		RegistryMirrors: req.RegistryMirrors, InsecureRegistries: req.InsecureRegistries,
	}
	if req.HTTPProxy != "" || req.HTTPSProxy != "" || req.NoProxy != "" {
		cfg.Proxy = &protocol.DockerProxyConfig{
			HTTPProxy: req.HTTPProxy, HTTPSProxy: req.HTTPSProxy, NoProxy: req.NoProxy,
		}
	}
	return cfg
}

// installMirrorOf returns the optional install-time mirror config; a request
// with no mirror fields keeps the nil path (validate an existing file only).
func installMirrorOf(req protocol.DockerManageRequest) *protocol.DockerMirrorConfig {
	if len(req.RegistryMirrors) == 0 && len(req.InsecureRegistries) == 0 &&
		req.HTTPProxy == "" && req.HTTPSProxy == "" && req.NoProxy == "" {
		return nil
	}
	cfg := mirrorConfigOf(req)
	return &cfg
}

// requireRoot is the root-only gate. A Docker host file write is not a user
// file operation: a non-root agent cannot write /etc/docker and must say so
// instead of reporting a confusing permission error from the filesystem.
func (d *dockerInstaller) requireRoot() error {
	if d.euid == nil || d.euid() != 0 {
		return errDockerHostRoot
	}
	return nil
}

func (d *dockerInstaller) beginHostOp() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.runs {
		return errDockerHostBusyOp
	}
	d.runs = true
	return nil
}

func (d *dockerInstaller) endHostOp() {
	d.mu.Lock()
	d.runs = false
	d.mu.Unlock()
}

// ApplyMirror writes the mirror config and, when Docker is installed, restarts
// and verifies it. Any failure after the write restores the previous file and
// restarts once more, so a bad mirror never leaves the host without Docker.
func (d *dockerInstaller) ApplyMirror(ctx context.Context,
	cfg protocol.DockerMirrorConfig) (protocol.DockerMirrorResult, error) {
	if err := d.requireRoot(); err != nil {
		return protocol.DockerMirrorResult{}, err
	}
	if err := dockerctl.NormalizeMirrorConfig(&cfg); err != nil {
		return protocol.DockerMirrorResult{}, err
	}
	if err := d.beginHostOp(); err != nil {
		return protocol.DockerMirrorResult{}, err
	}
	defer d.endHostOp()

	base, existed, err := d.readDaemonFile()
	if err != nil {
		return protocol.DockerMirrorResult{}, err
	}
	merged, err := dockerctl.MergeDaemonConfig(base, cfg)
	if err != nil {
		return protocol.DockerMirrorResult{}, err
	}
	backup, err := d.backupDaemon(base, existed)
	if err != nil {
		return protocol.DockerMirrorResult{}, err
	}
	if err := writeDaemonFile(d.daemonPath, merged); err != nil {
		return protocol.DockerMirrorResult{}, err
	}
	result := protocol.DockerMirrorResult{
		DaemonConfig: d.daemonPath, Backup: backup,
		Mirrors: cfg.RegistryMirrors, InsecureRegistries: cfg.InsecureRegistries,
		Proxy: cfg.Proxy, WrittenAt: d.now(),
	}
	if !d.dockerInstalled(ctx) {
		// Configured before the package exists: the install plan applies this
		// file before it starts the service.
		result.RestartSkipped, result.Verified = true, true
		return result, nil
	}
	if err := d.restartDocker(ctx); err != nil {
		return result, d.rollbackMirror(ctx, base, existed, "重启 Docker 失败："+err.Error())
	}
	result.Restarted = true
	if err := d.verifyAfterRestart(ctx, base, existed, cfg.RegistryMirrors, &result); err != nil {
		return result, err
	}
	return result, nil
}

// verifyAfterRestart waits for the unit to come back and then asks the daemon
// itself whether it uses the mirrors. Only a daemon that answers with the
// wrong list rolls the file back; a daemon that is not up yet keeps the
// written file and says so, because restarting again would not fix it.
func (d *dockerInstaller) verifyAfterRestart(ctx context.Context, base []byte, existed bool,
	want []string, result *protocol.DockerMirrorResult) error {
	init := d.serviceInit()
	if _, ready := d.waitDaemonBudget(ctx, init, true, dockerMirrorReadyWait); !ready {
		return dockerctl.Coded(protocol.CodeDockerError,
			"Docker 已重启但服务未就绪，配置已写入但未验证；请检查服务状态后重试")
	}
	verified, err := d.verifyMirrors(ctx, want)
	switch {
	case err == nil:
		result.Verified, result.VerifiedMirrors = true, verified
		return nil
	case errors.Is(err, errDockerDaemonNotReady):
		return dockerctl.Coded(protocol.CodeDockerError,
			"镜像源未验证：配置已保留；"+err.Error())
	default:
		return d.rollbackMirror(ctx, base, existed, "镜像源验证失败："+err.Error())
	}
}

// rollbackMirror restores the previous bytes and restarts the daemon again. The
// original failure stays in the returned message; a rollback failure is
// appended because it is the more urgent fact for the operator.
func (d *dockerInstaller) rollbackMirror(ctx context.Context, base []byte, existed bool,
	cause string) error {
	restoreErr := restoreDaemonFile(d.daemonPath, base, existed)
	restartErr := d.restartDocker(ctx)
	switch {
	case restoreErr != nil && restartErr != nil:
		return dockerctl.Coded(protocol.CodeDockerError,
			cause+"；回滚失败："+restoreErr.Error()+"；重启失败："+restartErr.Error())
	case restoreErr != nil:
		return dockerctl.Coded(protocol.CodeDockerError, cause+"；回滚失败："+restoreErr.Error())
	case restartErr != nil:
		return dockerctl.Coded(protocol.CodeDockerError, cause+"；已恢复文件，但重启失败："+restartErr.Error())
	default:
		return dockerctl.Coded(protocol.CodeDockerError, cause+"；已恢复原配置")
	}
}

// readMirrorStatus fills the status card with the current file contents. A
// missing file is normal; an invalid one is reported instead of hidden.
func (d *dockerInstaller) readMirrorStatus(out *protocol.DockerHostStatus) {
	base, existed, err := d.readDaemonFile()
	if err != nil {
		out.DaemonConfigError = err.Error()
		return
	}
	if !existed {
		return
	}
	cfg, err := dockerctl.ParseDaemonConfig(base)
	if err != nil {
		out.DaemonConfigError = err.Error()
		return
	}
	out.Mirrors = cfg.RegistryMirrors
	out.InsecureRegistries = cfg.InsecureRegistries
	out.Proxy = cfg.Proxy
}

// prepareDaemonConfig is the install plan's pre-service step. With an
// install-time mirror it writes that config (backup first); without one it only
// validates the file the settings page may have written, so a malformed
// document fails the plan instead of a service that refuses to start.
func (d *dockerInstaller) prepareDaemonConfig(mirror *protocol.DockerMirrorConfig) (string, error) {
	if mirror == nil {
		return d.ensureDaemonConfig()
	}
	cfg := *mirror
	if err := dockerctl.NormalizeMirrorConfig(&cfg); err != nil {
		return "", err
	}
	base, existed, err := d.readDaemonFile()
	if err != nil {
		return "", err
	}
	merged, err := dockerctl.MergeDaemonConfig(base, cfg)
	if err != nil {
		return "", err
	}
	if _, err := d.backupDaemon(base, existed); err != nil {
		return "", err
	}
	if err := writeDaemonFile(d.daemonPath, merged); err != nil {
		return "", err
	}
	return fmt.Sprintf("已写入 %s：%d 个镜像源，%d 个 insecure registry",
		d.daemonPath, len(cfg.RegistryMirrors), len(cfg.InsecureRegistries)), nil
}

// ensureDaemonConfig is the install plan's pre-service step for the
// saved-before-install flow.
func (d *dockerInstaller) ensureDaemonConfig() (string, error) {
	base, existed, err := d.readDaemonFile()
	if err != nil {
		return "", err
	}
	if !existed {
		return "没有镜像源配置，跳过", nil
	}
	if err := dockerctl.ValidateDaemonConfig(base); err != nil {
		return "", err
	}
	cfg, err := dockerctl.ParseDaemonConfig(base)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("已确认 %s：%d 个镜像源，%d 个 insecure registry",
		d.daemonPath, len(cfg.RegistryMirrors), len(cfg.InsecureRegistries)), nil
}

func (d *dockerInstaller) readDaemonFile() ([]byte, bool, error) {
	return readDaemonFile(d.daemonPath)
}

func (d *dockerInstaller) dockerInstalled(ctx context.Context) bool {
	return d.version(ctx, "docker", "--version") != ""
}

// restartDocker restarts the service through the init system the agent
// detected. The argv is fixed; the panel never names a command.
func (d *dockerInstaller) restartDocker(ctx context.Context) error {
	argv, _ := dockerServiceArgv(d.serviceInit(), "restart")
	runCtx, cancel := context.WithTimeout(ctx, dockerRestartTimeout)
	defer cancel()
	stdout, stderr, err := d.runner.Run(runCtx, nil, argv[0], argv[1:]...)
	if err != nil {
		return fmt.Errorf("%v（%s）", err, dockerStepOutput(stdout, stderr))
	}
	return nil
}

// serviceInit is the init system the service commands run under. A host
// without systemd or openrc still has the SysV wrapper.
func (d *dockerInstaller) serviceInit() string {
	if init := d.initSystem(); init != "none" {
		return init
	}
	return "sysv"
}

// verifyMirrors reads the mirrors back from `docker info`. Docker itself is the
// authority: a daemon that ignored the file is exactly the failure the settings
// page must not report as success. A daemon that does not answer yet is
// retried until the budget ends and then reported as not ready, which is not a
// verdict on the mirror.
func (d *dockerInstaller) verifyMirrors(ctx context.Context, want []string) ([]string, error) {
	budget := dockerVerifyTimeout
	if d.verifyWait > 0 {
		budget = d.verifyWait
	}
	runCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	for {
		got, err := d.mirrorList(runCtx)
		if err == nil {
			for _, mirror := range want {
				if !containsMirror(got, mirror) {
					return got, fmt.Errorf("docker info 未列出镜像源 %s", mirror)
				}
			}
			return got, nil
		}
		// The daemon answered with something unusable: that is a verdict on
		// the verification, not a start-up delay, so it is not retried.
		if !errors.Is(err, errDockerDaemonNotReady) || runCtx.Err() != nil {
			return nil, err
		}
		select {
		case <-runCtx.Done():
			return nil, err
		case <-time.After(dockerVerifyRetryPeriod):
		}
	}
}

// mirrorList is one `docker info` call. A failure to reach the daemon carries
// errDockerDaemonNotReady; an unparsable list does not, because the daemon
// did answer.
func (d *dockerInstaller) mirrorList(ctx context.Context) ([]string, error) {
	stdout, stderr, err := d.runner.Run(ctx, nil, "docker", "info",
		"--format", "{{json .RegistryConfig.Mirrors}}")
	if err != nil {
		return nil, fmt.Errorf("%w：docker info 失败：%v（%s）",
			errDockerDaemonNotReady, err, dockerStepOutput(stdout, stderr))
	}
	return parseMirrorList(string(stdout))
}

func parseMirrorList(raw string) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	var out []string
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
		return nil, fmt.Errorf("docker info 返回的镜像源列表无法解析：%v", err)
	}
	return out, nil
}

func containsMirror(list []string, want string) bool {
	target := strings.TrimSuffix(strings.TrimSpace(want), "/")
	for _, item := range list {
		if strings.TrimSuffix(strings.TrimSpace(item), "/") == target {
			return true
		}
	}
	return false
}
