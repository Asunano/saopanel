package docker

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

type imageTagRequest struct {
	Source string `json:"source"`
	Target string `json:"target"`
}

type imagePushRequest struct {
	Reference string `json:"reference"`
	Username  string `json:"username,omitempty"`
	Password  string `json:"password,omitempty"`
}

type imageSaveRequest struct {
	Reference string `json:"reference"`
}

// imageArchiveRequest names an archive the agent's image upload already put in
// its own inbox. The panel never receives the bytes, so there is nothing to
// stage here.
type imageArchiveRequest struct {
	Path string `json:"path"`
}

func (m *Module) handleImageTag(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	var body imageTagRequest
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeDockerError(w, dockerctl.Coded(protocol.CodeDockerRequestInvalid, "标记请求无效："+err.Error()))
		return
	}
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.tagImage(ctx, body.Source, body.Target)
	})
}

func (m *Module) handleImagePush(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	var body imagePushRequest
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeDockerError(w, dockerctl.Coded(protocol.CodeDockerRequestInvalid, "推送请求无效："+err.Error()))
		return
	}
	out, err := m.pushImage(r.Context(), body.Reference, body.Username, body.Password)
	if err != nil {
		writeDockerError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, out)
}

func (m *Module) handlePushStatus(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	out, err := m.pushStatus(r.Context())
	if err != nil {
		writeDockerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handlePushCancel(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	out, err := m.cancelPush(r.Context())
	if err != nil {
		writeDockerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleImageSave(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	var body imageSaveRequest
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeDockerError(w, dockerctl.Coded(protocol.CodeDockerRequestInvalid, "导出请求无效："+err.Error()))
		return
	}
	m.serveDocker(w, r, func(ctx context.Context) (any, error) {
		return m.saveImage(ctx, body.Reference)
	})
}

// handleImageExport streams one previously exported tar to the browser. The
// file lives under the panel's own state tree; the name was produced by the
// agent and is checked again here. A disabled module answers docker_disabled
// like every other non-status route.
func (m *Module) handleImageExport(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	path, err := m.exportPath(r.URL.Query().Get("name"))
	if err != nil {
		writeDockerError(w, err)
		return
	}
	file, err := os.Open(path)
	if err != nil {
		writeDockerError(w, dockerctl.Coded(protocol.CodeDockerImageNotFound, "导出文件不存在或已过期"))
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		writeDockerError(w, dockerctl.Coded(protocol.CodeDockerError, "导出文件不可读"))
		return
	}
	dockerAudit(r.Context(), "docker.image.export_download", map[string]any{
		"name": filepath.Base(path), "bytes": info.Size(),
	})
	w.Header().Set("Content-Type", "application/x-tar")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filepath.Base(path)+`"`)
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
}

func (m *Module) handleImageLoad(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	var body imageArchiveRequest
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeDockerError(w, dockerctl.Coded(protocol.CodeDockerRequestInvalid, "导入请求无效："+err.Error()))
		return
	}
	path := strings.TrimSpace(body.Path)
	if path == "" {
		writeDockerError(w, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"导入必须使用镜像上传返回的 agent 路径"))
		return
	}
	out, err := m.loadImage(r.Context(), path)
	if err != nil {
		writeDockerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleImageBuild(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	var body imageArchiveRequest
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeDockerError(w, dockerctl.Coded(protocol.CodeDockerRequestInvalid, "构建请求无效："+err.Error()))
		return
	}
	path := strings.TrimSpace(body.Path)
	if path == "" {
		writeDockerError(w, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"构建必须使用镜像上传返回的 agent 路径"))
		return
	}
	tag := r.URL.Query().Get("tag")
	dockerfile := r.URL.Query().Get("dockerfile")
	out, err := m.buildImage(r.Context(), path, tag, dockerfile)
	if err != nil {
		writeDockerError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, out)
}

func (m *Module) handleBuildStatus(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	out, err := m.buildStatus(r.Context())
	if err != nil {
		writeDockerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleBuildCancel(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w, r) {
		return
	}
	out, err := m.cancelBuild(r.Context())
	if err != nil {
		writeDockerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
