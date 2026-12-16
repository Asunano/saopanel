package dockerctl

// Compose actions that carry a file. The YAML itself is validated by the agent
// (it honestly needs a YAML parser and a policy list); the panel checks shape,
// size and the project name so an obviously bad request never leaves the panel.

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"saopanel/pkg/protocol"
)

// MaxComposeFile bounds one stored compose file.
const MaxComposeFile = 128 << 10

// normalizeComposeAction reports whether the action belonged to this file.
func normalizeComposeAction(req *protocol.DockerManageRequest) (bool, error) {
	switch req.Action {
	case protocol.DockerActionComposeStorage:
		return true, onlyEmpty(req)
	case protocol.DockerActionComposeSave:
		return true, normalizeComposeSave(req)
	case protocol.DockerActionComposeFile, protocol.DockerActionComposeApply:
		return true, normalizeComposeProject(req)
	case protocol.DockerActionComposeLogs:
		return true, normalizeComposeLogs(req)
	case protocol.DockerActionComposeRemove:
		return true, normalizeComposeRemove(req)
	case protocol.DockerActionComposePull, protocol.DockerActionComposeRestart,
		protocol.DockerActionComposeBackup:
		return true, normalizeComposeProject(req)
	case protocol.DockerActionComposeRebuild:
		return true, normalizeComposeRebuild(req)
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
	if err := onlyEmptyExcept(req, "project", "yaml", "env", "up", "project_dir", "pull"); err != nil {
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
	dir, err := NormalizeComposeProjectDir(req.ProjectDir)
	if err != nil {
		return err
	}
	req.ProjectDir = dir
	return NormalizeComposeEnv(req.Env)
}

// MaxComposeProjectDir bounds the custom directory string. The value is a path,
// not a document, so this is generous but finite.
const MaxComposeProjectDir = 1024

// NormalizeComposeProjectDir validates the shape of a custom Compose project
// directory before it leaves the panel. The agent re-checks it against its own
// roots and existing projects; this function only refuses what is obviously
// wrong: a relative path, the filesystem root, a ".." segment, a NUL byte or the
// Docker socket. Empty is valid and means "use the default root".
func NormalizeComposeProjectDir(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if len(s) > MaxComposeProjectDir {
		return "", Coded(protocol.CodeDockerComposeInvalid, "项目目录过长")
	}
	if strings.ContainsRune(s, '\x00') || !utf8.ValidString(s) {
		return "", Coded(protocol.CodeDockerComposeInvalid, "项目目录含非法字符")
	}
	if !filepath.IsAbs(s) {
		return "", Coded(protocol.CodeDockerComposeInvalid, "项目目录必须是绝对路径")
	}
	for _, part := range strings.Split(filepath.ToSlash(s), "/") {
		if part == ".." {
			return "", Coded(protocol.CodeDockerComposeInvalid, "项目目录不能含 ..")
		}
	}
	clean := filepath.Clean(s)
	if clean == "/" {
		return "", Coded(protocol.CodeDockerComposeInvalid, "项目目录不能是 /")
	}
	if clean == dockerSocketPath || strings.HasPrefix(clean, dockerSocketPath+"/") ||
		hasPathComponent(clean, "docker.sock") {
		return "", Coded(protocol.CodeDockerComposeInvalid, "项目目录不能是 docker.sock")
	}
	return clean, nil
}

// dockerSocketPath is the one host socket a Compose project directory must
// never name. It is a path check, not a bind policy; the bind rules live in the
// agent.
const dockerSocketPath = "/var/run/docker.sock"

func hasPathComponent(p, name string) bool {
	for _, part := range strings.Split(filepath.ToSlash(p), "/") {
		if part == name {
			return true
		}
	}
	return false
}

// MaxComposeEnv bounds the .env body. It may hold secrets, so it is kept small
// and is never echoed into an audit event.
const MaxComposeEnv = 64 << 10

// NormalizeComposeEnv accepts blank lines, comments and KEY=VALUE. A NUL or an
// invalid UTF-8 byte is refused; the agent writes the bytes it was given.
func NormalizeComposeEnv(env string) error {
	if env == "" {
		return nil
	}
	if len(env) > MaxComposeEnv {
		return Coded(protocol.CodeDockerComposeInvalid, ".env 超过 64 KiB")
	}
	if !utf8.ValidString(env) || strings.ContainsRune(env, '\x00') {
		return Coded(protocol.CodeDockerComposeInvalid, ".env 含非法字符")
	}
	for i, line := range strings.Split(env, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key, _, ok := strings.Cut(trimmed, "=")
		if !ok || strings.TrimSpace(key) == "" || strings.ContainsAny(key, " \t") {
			return Coded(protocol.CodeDockerComposeInvalid,
				fmt.Sprintf(".env 第 %d 行必须是 KEY=VALUE 或注释", i+1))
		}
	}
	return nil
}

// normalizeComposeRebuild needs the project in both the path field and the
// confirm: the agent compares them, so a mistyped confirmation is refused before
// the CLI runs.
func normalizeComposeRebuild(req *protocol.DockerManageRequest) error {
	if err := onlyEmptyExcept(req, "project", "confirm"); err != nil {
		return err
	}
	project, err := NormalizeProject(req.Project)
	if err != nil {
		return err
	}
	req.Project = project
	return normalizeConfirmField(req)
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
