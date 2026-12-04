package docker

// Image lifecycle at the module level: tag, push, export, import and build.
// Export/import/build move bytes through the panel's own state tree, because the
// docker module is co-located by design: the agent re-validates every path
// against its own root before it reads anything.

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"saopanel/internal/archive"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// MaxImageArchive bounds one uploaded or exported archive.
const MaxImageArchive = 4 << 30

func (m *Module) imageInbox() string {
	return filepath.Join(m.deps.Root, "state", "images", "inbox")
}

func (m *Module) imageExports() string {
	return filepath.Join(m.deps.Root, "state", "images", "exports")
}

func (m *Module) tagImage(ctx context.Context, source, target string) (protocol.DockerImageTagResult, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionImageTag, ID: source, Reference: target,
	})
	if err != nil {
		return protocol.DockerImageTagResult{}, err
	}
	out, err := decodeAgent[protocol.DockerImageTagResult](raw, "镜像标记结果")
	if err == nil {
		dockerAudit(ctx, "docker.image.tag", map[string]any{
			"source": out.Source, "target": out.Target,
		})
	}
	return out, err
}

func (m *Module) pushImage(ctx context.Context, reference, username, password string) (protocol.DockerPushProgress, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionImagePush, Reference: reference,
		Username: username, Password: password,
	})
	if err != nil {
		return protocol.DockerPushProgress{}, err
	}
	out, err := decodeAgent[protocol.DockerPushProgress](raw, "镜像推送进度")
	if err == nil {
		// The credential is never part of the audit record.
		dockerAudit(ctx, "docker.image.push", map[string]any{
			"reference": out.Reference, "registry": out.Registry,
		})
	}
	return out, err
}

func (m *Module) pushStatus(ctx context.Context) (protocol.DockerPushProgress, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{Action: protocol.DockerActionPushStatus})
	if err != nil {
		return protocol.DockerPushProgress{}, err
	}
	return decodeAgent[protocol.DockerPushProgress](raw, "镜像推送进度")
}

func (m *Module) cancelPush(ctx context.Context) (protocol.DockerPushProgress, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{Action: protocol.DockerActionPushCancel})
	if err != nil {
		return protocol.DockerPushProgress{}, err
	}
	return decodeAgent[protocol.DockerPushProgress](raw, "镜像推送进度")
}

func (m *Module) saveImage(ctx context.Context, reference string) (protocol.DockerImageSaveResult, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionImageSave, Reference: reference,
	})
	if err != nil {
		return protocol.DockerImageSaveResult{}, err
	}
	out, err := decodeAgent[protocol.DockerImageSaveResult](raw, "镜像导出结果")
	if err == nil {
		dockerAudit(ctx, "docker.image.save", map[string]any{
			"reference": out.Reference, "bytes": out.Bytes, "name": out.Name,
		})
	}
	return out, err
}

func (m *Module) loadImage(ctx context.Context, path string) (protocol.DockerImageLoadResult, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionImageLoad, Path: path,
	})
	if err != nil {
		return protocol.DockerImageLoadResult{}, err
	}
	out, err := decodeAgent[protocol.DockerImageLoadResult](raw, "镜像导入结果")
	if err == nil {
		dockerAudit(ctx, "docker.image.load", map[string]any{
			"bytes": out.Bytes, "loaded": len(out.Loaded),
		})
	}
	return out, err
}

func (m *Module) buildImage(ctx context.Context, path, tag, dockerfile string) (protocol.DockerBuildProgress, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionImageBuild, Path: path,
		Reference: tag, Dockerfile: dockerfile,
	})
	if err != nil {
		return protocol.DockerBuildProgress{}, err
	}
	out, err := decodeAgent[protocol.DockerBuildProgress](raw, "镜像构建进度")
	if err == nil {
		dockerAudit(ctx, "docker.image.build", map[string]any{"tag": out.Tag})
	}
	return out, err
}

func (m *Module) buildStatus(ctx context.Context) (protocol.DockerBuildProgress, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{Action: protocol.DockerActionBuildStatus})
	if err != nil {
		return protocol.DockerBuildProgress{}, err
	}
	return decodeAgent[protocol.DockerBuildProgress](raw, "镜像构建进度")
}

func (m *Module) cancelBuild(ctx context.Context) (protocol.DockerBuildProgress, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{Action: protocol.DockerActionBuildCancel})
	if err != nil {
		return protocol.DockerBuildProgress{}, err
	}
	return decodeAgent[protocol.DockerBuildProgress](raw, "镜像构建进度")
}

// receiveUpload stages one request body in the inbox and returns its path.
func (m *Module) receiveUpload(w http.ResponseWriter, r *http.Request, suffix string) (string, int64, error) {
	r.Body = http.MaxBytesReader(w, r.Body, MaxImageArchive)
	path, n, err := archive.Stage(m.imageInbox(), r.Body, suffix, MaxImageArchive)
	if err != nil {
		if errors.Is(err, archive.ErrUploadTooLarge) {
			return "", 0, dockerctl.Coded(protocol.CodeDockerRequestInvalid, "上传超过 4 GiB")
		}
		return "", 0, dockerctl.Coded(protocol.CodeDockerError, "上传失败："+err.Error())
	}
	return path, n, nil
}

// exportPath resolves a download name inside the export directory.
func (m *Module) exportPath(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, "/\\") || strings.Contains(name, "..") {
		return "", dockerctl.Coded(protocol.CodeDockerRequestInvalid, "导出文件名无效")
	}
	dir := filepath.Clean(m.imageExports())
	path := filepath.Join(dir, name)
	if filepath.Dir(path) != dir {
		return "", dockerctl.Coded(protocol.CodeDockerRequestInvalid, "导出文件名无效")
	}
	return path, nil
}
