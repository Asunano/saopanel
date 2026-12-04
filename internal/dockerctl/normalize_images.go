package dockerctl

// Image lifecycle request shapes: tag, push, export, import, build. Credentials
// are validated for shape only — the panel never stores them and the audit log
// never sees them.

import (
	"strings"

	"saopanel/pkg/protocol"
)

const (
	maxCredential     = 512
	maxDockerfileName = 128
)

func normalizeImageAction(req *protocol.DockerManageRequest) (bool, error) {
	switch req.Action {
	case protocol.DockerActionImageTag:
		return true, normalizeImageTag(req)
	case protocol.DockerActionImagePush:
		return true, normalizeImagePush(req)
	case protocol.DockerActionPushStatus, protocol.DockerActionPushCancel,
		protocol.DockerActionBuildStatus, protocol.DockerActionBuildCancel:
		return true, onlyEmpty(req)
	case protocol.DockerActionImageSave:
		return true, normalizePull(req)
	case protocol.DockerActionImageLoad:
		return true, normalizeImageLoad(req)
	case protocol.DockerActionImageBuild:
		return true, normalizeImageBuild(req)
	default:
		return false, nil
	}
}

func normalizeImageTag(req *protocol.DockerManageRequest) error {
	if err := onlyEmptyExcept(req, "id", "reference"); err != nil {
		return err
	}
	source, err := NormalizeImageRef(req.ID)
	if err != nil {
		return err
	}
	req.ID = source
	target, err := NormalizeImageRef(req.Reference)
	if err != nil {
		return err
	}
	req.Reference = target
	return nil
}

func normalizeImagePush(req *protocol.DockerManageRequest) error {
	if err := onlyEmptyExcept(req, "reference", "username", "password"); err != nil {
		return err
	}
	ref, err := NormalizeImageRef(req.Reference)
	if err != nil {
		return err
	}
	req.Reference = ref
	for _, value := range []string{req.Username, req.Password} {
		if len(value) > maxCredential || strings.ContainsAny(value, "\x00\r\n") {
			return requestInvalid("仓库凭据过长或含控制字符")
		}
	}
	if req.Username == "" && req.Password != "" {
		return requestInvalid("只填密码时也必须填用户名")
	}
	return nil
}

func normalizeImageLoad(req *protocol.DockerManageRequest) error {
	if err := onlyEmptyExcept(req, "path"); err != nil {
		return err
	}
	path, err := normalizeNodePath(req.Path)
	if err != nil {
		return err
	}
	req.Path = path
	return nil
}

func normalizeImageBuild(req *protocol.DockerManageRequest) error {
	if err := onlyEmptyExcept(req, "path", "reference", "dockerfile"); err != nil {
		return err
	}
	path, err := normalizeNodePath(req.Path)
	if err != nil {
		return err
	}
	req.Path = path
	ref, err := NormalizeImageRef(req.Reference)
	if err != nil {
		return err
	}
	req.Reference = ref
	if len(req.Dockerfile) > maxDockerfileName || strings.ContainsAny(req.Dockerfile, "/\\\x00\r\n") {
		return requestInvalid("Dockerfile 名无效")
	}
	return nil
}

// normalizeNodePath is a shape check only: the agent decides whether the path
// is one of its own upload files.
func normalizeNodePath(raw string) (string, error) {
	path := strings.TrimSpace(raw)
	if path == "" {
		return "", requestInvalid("文件路径不能为空")
	}
	if len(path) > 1024 || strings.ContainsAny(path, "\x00\r\n") || strings.Contains(path, "..") {
		return "", requestInvalid("文件路径无效")
	}
	return path, nil
}
