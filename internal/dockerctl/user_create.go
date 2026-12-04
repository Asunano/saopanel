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
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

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
)

var volumeNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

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

// normalizeBindSyntax validates "source:destination[:ro|:rw]" and returns the
// canonical spelling. Host-path authorisation happens later, on the agent.
func normalizeBindSyntax(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > maxMountPath || hasControl(s) {
		return "", requestInvalid("挂载格式无效")
	}
	mode := ""
	if idx := strings.LastIndex(s, ":"); idx > 0 {
		switch s[idx+1:] {
		case "ro", "rw":
			mode, s = s[idx+1:], s[:idx]
		}
	}
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return "", requestInvalid("挂载必须是 源:容器内路径（可选 :ro）")
	}
	source, dest := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	if err := checkMountPath(dest); err != nil {
		return "", err
	}
	switch {
	case strings.HasPrefix(source, "/"):
		if filepath.Clean(source) == "/" || hasDotDot(source) {
			return "", requestInvalid("挂载源路径无效")
		}
	case volumeNamePattern.MatchString(source):
	default:
		return "", requestInvalid("挂载源必须是命名卷或绝对路径")
	}
	if mode != "" {
		return source + ":" + dest + ":" + mode, nil
	}
	return source + ":" + dest, nil
}

func checkMountPath(dest string) error {
	if !strings.HasPrefix(dest, "/") || hasDotDot(dest) || hasControl(dest) {
		return requestInvalid("容器内路径必须是绝对路径且不含 ..")
	}
	return nil
}

func hasDotDot(s string) bool {
	for _, part := range strings.Split(s, "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) || r == '\uFFFD' {
			return true
		}
	}
	return false
}

// CreateUserContainer creates one admin-defined container and starts it. roots
// are the only host trees a bind may point at, after symlink resolution.
func (c *Client) CreateUserContainer(ctx context.Context, spec protocol.DockerCreateSpec,
	roots []string) (protocol.DockerCreateResult, error) {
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
	binds, err := userBinds(spec.Binds, roots)
	if err != nil {
		return protocol.DockerCreateResult{}, err
	}
	id, err := c.CreateContainer(ctx, ContainerSpec{
		Name: spec.Name, Image: spec.Image, Cmd: spec.Cmd, Env: spec.Env,
		Binds: binds, Ports: ports, Restart: spec.Restart,
	})
	if err != nil {
		return protocol.DockerCreateResult{}, err
	}
	if err := c.StartContainer(ctx, id); err != nil {
		// A created but dead container is worse than none: the name stays taken
		// and the page shows a stopped row nobody asked for.
		_ = c.RemoveContainerByID(ctx, id, true)
		return protocol.DockerCreateResult{}, fmt.Errorf(
			"容器 %s 已创建但启动失败，已回滚：%w", spec.Name, err)
	}
	return protocol.DockerCreateResult{
		ID: id, Name: spec.Name, Image: spec.Image, Started: true,
	}, nil
}

// userBinds enforces the bind roots. A named volume needs no path; a host path
// is resolved (symlinks included) and must stay under one of roots.
func userBinds(raw []string, roots []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		bind, err := normalizeBindSyntax(item)
		if err != nil {
			return nil, err
		}
		source := strings.SplitN(bind, ":", 2)[0]
		if strings.HasPrefix(source, "/") {
			if err := checkHostBind(source, roots); err != nil {
				return nil, err
			}
		}
		out = append(out, bind)
	}
	return out, nil
}

func checkHostBind(source string, roots []string) error {
	resolved, err := filepath.EvalSymlinks(source)
	if err != nil {
		return requestInvalid("挂载源 " + source + " 不存在")
	}
	clean := filepath.Clean(resolved)
	for _, root := range roots {
		root = filepath.Clean(strings.TrimSpace(root))
		if root == "" || root == "/" {
			continue
		}
		if clean == root || strings.HasPrefix(clean, root+string(os.PathSeparator)) {
			return nil
		}
	}
	return requestInvalid("挂载源 " + source + " 不在面板目录（www、data）内")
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
