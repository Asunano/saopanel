package docker

// The two write paths that create or rename a container. Both re-check the
// allowlist before the agent is called: a new name that the panel cannot manage
// afterwards would leave an orphan row the page can only read.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// createContainer validates the spec, pins the name the allowlist must accept,
// then lets the agent create and start it.
func (m *Module) createContainer(ctx context.Context, spec *protocol.DockerCreateSpec) (protocol.DockerCreateResult, error) {
	if spec == nil {
		return protocol.DockerCreateResult{}, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"缺少容器创建参数")
	}
	generated := false
	if strings.TrimSpace(spec.Name) == "" {
		spec.Name = generatedContainerName()
		generated = true
	}
	if err := dockerctl.NormalizeCreateSpec(spec); err != nil {
		return protocol.DockerCreateResult{}, err
	}
	if !m.allowed(spec.Name) {
		return protocol.DockerCreateResult{}, createNotAllowed(spec.Name, generated)
	}
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionCreate, Spec: spec,
	})
	if err != nil {
		return protocol.DockerCreateResult{}, err
	}
	out, err := decodeAgent[protocol.DockerCreateResult](raw, "容器创建结果")
	if err == nil {
		dockerAudit(ctx, "docker.container.create", map[string]any{
			"container": out.Name, "container_id": out.ID, "image": out.Image,
		})
	}
	return out, err
}

// renameContainer renames a managed container that the panel did not install.
// An app-managed container is refused: its name is the appstore's handle, and a
// rename would strand the installation row.
func (m *Module) renameContainer(ctx context.Context, id, name string) (protocol.DockerRenameResult, error) {
	detail, err := m.managedContainer(ctx, id)
	if err != nil {
		return protocol.DockerRenameResult{}, err
	}
	newName, err := dockerctl.NormalizeContainerRef(name)
	if err != nil {
		return protocol.DockerRenameResult{}, err
	}
	if detail.Managed && detail.AppID != "" {
		return protocol.DockerRenameResult{}, dockerctl.Coded(protocol.CodeDockerNotAllowed,
			"容器 "+detail.Name+" 由应用 "+detail.AppID+" 托管，不能重命名；请在应用商店升级或卸载")
	}
	if !m.allowed(newName) {
		return protocol.DockerRenameResult{}, notAllowed(newName)
	}
	if newName == detail.Name {
		return protocol.DockerRenameResult{ID: detail.ID, From: detail.Name, To: newName}, nil
	}
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionRename, ID: detail.ID, Name: newName,
	})
	if err != nil {
		return protocol.DockerRenameResult{}, err
	}
	out, err := decodeAgent[protocol.DockerRenameResult](raw, "容器重命名结果")
	if err == nil {
		dockerAudit(ctx, "docker.container.rename", map[string]any{
			"container_id": out.ID, "from": out.From, "to": out.To,
		})
	}
	return out, err
}

// createNotAllowed explains the allowlist in the one place an operator meets it
// while typing a name, including the generated-name case.
func createNotAllowed(name string, generated bool) error {
	hint := "请填写符合白名单的容器名，或开启“允许所有容器”"
	if generated {
		hint = "未填写容器名时面板会自动生成 " + name + "；请填写符合白名单的名字，或开启“允许所有容器”"
	}
	return dockerctl.Coded(protocol.CodeDockerNotAllowed,
		"新容器名 "+name+" 不在 docker.allowed_containers 白名单；"+hint)
}

// generatedContainerName is a stable-looking but unique default. It only has to
// satisfy the Docker name grammar.
func generatedContainerName() string {
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "sp-container"
	}
	return "sp-" + hex.EncodeToString(buf[:])
}
