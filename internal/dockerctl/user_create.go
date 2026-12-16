package dockerctl

// Admin-defined container creation. This is the one path where a panel operator
// picks the image, name, ports, environment, mounts and argv. It reuses the
// installer's ContainerSpec, so the same closed HostConfig applies: no
// privileged mode, no host network, no capabilities, no arbitrary daemon JSON.
//
// Mounts are the only field that can reach outside the container. A named
// volume is always allowed; a host path must resolve inside one of the roots the
// agent hands in (the panel's own www/ and data/ trees), and symlinks are
// resolved before that check so a link cannot tunnel out.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"saopanel/pkg/protocol"
)

const (
	maxEnvEntries = 64
	maxEnvLength  = 4096
	maxEnvKey     = 128
	maxCmdEntries = 32
	maxCmdLength  = 4096
	maxBindCount  = 32
	maxMountPath  = 512
	// createRollbackTimeout bounds the delete that undoes a failed start. It is
	// deliberately independent of the caller's budget.
	createRollbackTimeout = 10 * time.Second
)

// NormalizeCreateSpec validates and canonicalises one create request. It checks
// syntax only: the panel decides whether the name is managed (allowlist) and the
// agent decides which host trees a bind may point at.
func NormalizeCreateSpec(spec *protocol.DockerCreateSpec) error {
	if spec == nil {
		return requestInvalid("缺少容器创建参数")
	}
	image, err := NormalizeImageRef(spec.Image)
	if err != nil {
		return err
	}
	spec.Image = image
	// An empty name is the normal UI case: the create form says a name is
	// optional and promises the panel fills one in. Both the panel and the
	// agent run this normalizer, so the generated name exists whichever
	// surface the caller used.
	if strings.TrimSpace(spec.Name) == "" {
		spec.Name = GeneratedContainerName()
	}
	name, err := NormalizeContainerRef(spec.Name)
	if err != nil {
		return err
	}
	spec.Name = name
	if err := normalizeCreatePorts(spec); err != nil {
		return err
	}
	if err := normalizeCreateEnv(spec); err != nil {
		return err
	}
	if err := normalizeCreateCmd(spec); err != nil {
		return err
	}
	if err := normalizeCreateBinds(spec); err != nil {
		return err
	}
	if err := normalizeBindRoot(spec); err != nil {
		return err
	}
	if err := normalizeCreateLimits(spec); err != nil {
		return err
	}
	return normalizeCreateRestart(spec)
}

func normalizeCreatePorts(spec *protocol.DockerCreateSpec) error {
	if len(spec.Ports) > MaxPortSpecs {
		return requestInvalid("端口映射最多 32 条")
	}
	out := make([]string, 0, len(spec.Ports))
	for _, raw := range spec.Ports {
		binding, err := ParsePortSpec(raw)
		if err != nil {
			return err
		}
		out = append(out, binding.Spec())
	}
	spec.Ports = out
	return nil
}

func normalizeCreateEnv(spec *protocol.DockerCreateSpec) error {
	if len(spec.Env) > maxEnvEntries {
		return requestInvalid("环境变量最多 64 条")
	}
	out := make([]string, 0, len(spec.Env))
	for _, item := range spec.Env {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		key, value, ok := strings.Cut(item, "=")
		if !ok {
			return requestInvalid("环境变量必须是 KEY=VALUE 形式")
		}
		key = strings.TrimSpace(key)
		if !validEnvKey(key) {
			return requestInvalid("环境变量名 " + key + " 无效")
		}
		if len(value) > maxEnvLength || hasControl(value) {
			return requestInvalid("环境变量 " + key + " 的值过长或含控制字符")
		}
		out = append(out, key+"="+value)
	}
	spec.Env = out
	return nil
}

func validEnvKey(key string) bool {
	if key == "" || len(key) > maxEnvKey {
		return false
	}
	for i, r := range key {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '_' ||
			i > 0 && (r >= '0' && r <= '9' || r == '.')
		if !ok {
			return false
		}
	}
	return true
}

func normalizeCreateCmd(spec *protocol.DockerCreateSpec) error {
	if len(spec.Cmd) > maxCmdEntries {
		return requestInvalid("覆盖命令最多 32 段")
	}
	for _, item := range spec.Cmd {
		if item == "" || len(item) > maxCmdLength || hasControl(item) {
			return requestInvalid("覆盖命令含空段、过长或含控制字符")
		}
	}
	return nil
}

func normalizeCreateBinds(spec *protocol.DockerCreateSpec) error {
	if len(spec.Binds) > maxBindCount {
		return requestInvalid("挂载最多 32 条")
	}
	out := make([]string, 0, len(spec.Binds))
	for _, item := range spec.Binds {
		if strings.TrimSpace(item) == "" {
			continue
		}
		bind, err := normalizeBindSyntax(item)
		if err != nil {
			return err
		}
		out = append(out, bind)
	}
	spec.Binds = out
	return nil
}

func normalizeCreateRestart(spec *protocol.DockerCreateSpec) error {
	switch spec.Restart = strings.TrimSpace(spec.Restart); spec.Restart {
	case "", "no", "always", "unless-stopped", "on-failure":
		return nil
	default:
		return requestInvalid("重启策略只能是 no、always、unless-stopped 或 on-failure")
	}
}

// CreateUserContainer creates one admin-defined container and starts it. roots
// are the only host trees an absolute bind may point at, after symlink
// resolution. bindRoot is the effective root relative sources resolve against
// (empty only when the caller has no bind root, which forbids relative binds).
func (c *Client) CreateUserContainer(ctx context.Context, spec protocol.DockerCreateSpec,
	roots []string, bindRoot string) (protocol.DockerCreateResult, error) {
	if err := NormalizeCreateSpec(&spec); err != nil {
		return protocol.DockerCreateResult{}, err
	}
	ports := make([]PortBinding, 0, len(spec.Ports))
	for _, raw := range spec.Ports {
		binding, err := ParsePortSpec(raw)
		if err != nil {
			return protocol.DockerCreateResult{}, err
		}
		ports = append(ports, binding)
	}
	binds, created, root, err := userBinds(spec.Binds, roots, bindRoot)
	if err != nil {
		return protocol.DockerCreateResult{}, err
	}
	if err := c.requireNetwork(ctx, spec.Network); err != nil {
		return protocol.DockerCreateResult{}, err
	}
	id, err := c.CreateContainer(ctx, ContainerSpec{
		Name: spec.Name, Image: spec.Image, Cmd: spec.Cmd, Env: spec.Env,
		Binds: binds, Ports: ports, Restart: spec.Restart,
		Network: spec.Network, MemoryBytes: spec.MemoryBytes, NanoCPUs: spec.NanoCPUs,
	})
	if err != nil {
		return protocol.DockerCreateResult{}, err
	}
	if err := c.StartContainer(ctx, id); err != nil {
		// A created but dead container is worse than none: the name stays taken
		// and the page shows a stopped row nobody asked for. The rollback runs on
		// its own budget, because the start may well have failed on an expired
		// one and a DELETE on that context would never reach the daemon.
		rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), createRollbackTimeout)
		rollbackErr := c.removeCreatedContainer(rollbackCtx, id)
		cancel()
		if rollbackErr != nil {
			return protocol.DockerCreateResult{}, fmt.Errorf(
				"容器 %s 已创建但启动失败，且回滚失败（请手动删除 %s）：%w", spec.Name, id, err)
		}
		return protocol.DockerCreateResult{}, fmt.Errorf(
			"容器 %s 已创建但启动失败，已回滚：%w", spec.Name, err)
	}
	return protocol.DockerCreateResult{
		ID: id, Name: spec.Name, Image: spec.Image, Started: true,
		BindRoot: root, ResolvedBinds: binds, CreatedDirs: created,
	}, nil
}

// RenameUserContainer renames one container after the same allowlist checks the
// panel performed. The daemon also rejects a name that is already in use.
func (c *Client) RenameUserContainer(ctx context.Context, id, name string) (protocol.DockerRenameResult, error) {
	ref, err := NormalizeContainerRef(id)
	if err != nil {
		return protocol.DockerRenameResult{}, err
	}
	newName, err := NormalizeContainerRef(name)
	if err != nil {
		return protocol.DockerRenameResult{}, err
	}
	from, err := c.ContainerName(ctx, ref)
	if err != nil {
		return protocol.DockerRenameResult{}, err
	}
	if err := c.RenameContainer(ctx, ref, newName); err != nil {
		return protocol.DockerRenameResult{}, err
	}
	return protocol.DockerRenameResult{ID: ref, From: from, To: newName}, nil
}
