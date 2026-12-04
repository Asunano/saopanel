package dockerctl

// Compose actions that carry a file. The YAML itself is validated by the agent
// (it honestly needs a YAML parser and a policy list); the panel checks shape,
// size and the project name so an obviously bad request never leaves the panel.

import (
	"strings"

	"saopanel/pkg/protocol"
)

// MaxComposeFile bounds one stored compose file.
const MaxComposeFile = 128 << 10

// normalizeComposeAction reports whether the action belonged to this file.
func normalizeComposeAction(req *protocol.DockerManageRequest) (bool, error) {
	switch req.Action {
	case protocol.DockerActionComposeSave:
		return true, normalizeComposeSave(req)
	case protocol.DockerActionComposeFile, protocol.DockerActionComposeApply:
		return true, normalizeComposeProject(req)
	case protocol.DockerActionComposeLogs:
		return true, normalizeComposeLogs(req)
	case protocol.DockerActionComposeRemove:
		return true, normalizeComposeRemove(req)
	default:
		return false, nil
	}
}

func normalizeComposeProject(req *protocol.DockerManageRequest) error {
	if err := onlyEmptyExcept(req, "project"); err != nil {
		return err
	}
	project, err := NormalizeProject(req.Project)
	if err != nil {
		return err
	}
	req.Project = project
	return nil
}

func normalizeComposeSave(req *protocol.DockerManageRequest) error {
	if err := onlyEmptyExcept(req, "project", "yaml"); err != nil {
		return err
	}
	project, err := NormalizeProject(req.Project)
	if err != nil {
		return err
	}
	req.Project = project
	if strings.TrimSpace(req.YAML) == "" {
		return Coded(protocol.CodeDockerComposeInvalid, "compose 文件不能为空")
	}
	if len(req.YAML) > MaxComposeFile {
		return Coded(protocol.CodeDockerComposeInvalid, "compose 文件超过 128 KiB")
	}
	return nil
}

func normalizeComposeLogs(req *protocol.DockerManageRequest) error {
	if err := onlyEmptyExcept(req, "project", "tail"); err != nil {
		return err
	}
	project, err := NormalizeProject(req.Project)
	if err != nil {
		return err
	}
	req.Project = project
	if req.Tail == 0 {
		req.Tail = defaultTail
	}
	if req.Tail < 1 || req.Tail > maxTail {
		return Coded(protocol.CodeDockerComposeInvalid, "日志 tail 必须在 1-5000 之间")
	}
	return nil
}

func normalizeComposeRemove(req *protocol.DockerManageRequest) error {
	if err := onlyEmptyExcept(req, "project", "confirm", "remove_volumes"); err != nil {
		return err
	}
	project, err := NormalizeProject(req.Project)
	if err != nil {
		return err
	}
	req.Project = project
	return normalizeConfirmField(req)
}
