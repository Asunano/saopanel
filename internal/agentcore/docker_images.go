package agentcore

// Image lifecycle on the node: tag, export to a file, import from a file. Push
// and build live in their own files because both are asynchronous.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

const (
	exportRetention = 24 * time.Hour
	exportNameMax   = 120
)

// imageManager owns the panel's export/inbox directories under the state tree.
// uploads is the chunked transfer surface that fills the inbox; build and load
// accept nothing that did not come from it.
type imageManager struct {
	client  *dockerctl.Client
	exports string
	inbox   string
	builds  string
	now     func() time.Time
	uploads *imageUploadManager
}

func newImageManager(root string, client *dockerctl.Client) *imageManager {
	state := filepath.Join(root, "state", "images")
	m := &imageManager{
		client: client, exports: filepath.Join(state, "exports"),
		inbox: filepath.Join(state, "inbox"), builds: filepath.Join(state, "builds"),
		now: time.Now,
	}
	m.uploads = newImageUploadManager(m.inbox, m.now)
	return m
}

// ImageUploads is the optional backend interface the HTTP upload routes use.
// A manager built without an inbox (a narrow test) answers nil, which the route
// maps to 503 instead of writing outside the tree.
func (a *agentDocker) ImageUploads() *imageUploadManager {
	if a == nil || a.images == nil {
		return nil
	}
	return a.images.uploads
}

// Tag points a new reference at an existing image.
func (m *imageManager) Tag(ctx context.Context, source, target string) (protocol.DockerImageTagResult, error) {
	return m.client.TagImage(ctx, source, target)
}

// Export writes `image save` output under the export directory and prunes old
// files: an export is a download waiting to happen, not a backup.
func (m *imageManager) Export(ctx context.Context, reference string) (protocol.DockerImageSaveResult, error) {
	ref, err := dockerctl.NormalizeImageRef(reference)
	if err != nil {
		return protocol.DockerImageSaveResult{}, err
	}
	if err := os.MkdirAll(m.exports, 0o700); err != nil {
		return protocol.DockerImageSaveResult{}, dockerctl.Coded(protocol.CodeDockerError,
			"无法创建导出目录")
	}
	m.pruneExports()
	name := exportFileName(ref, m.now())
	dest := filepath.Join(m.exports, name)
	bytes, err := m.client.ExportImage(ctx, ref, dest)
	if err != nil {
		_ = os.Remove(dest)
		return protocol.DockerImageSaveResult{}, err
	}
	return protocol.DockerImageSaveResult{
		Reference: ref, Name: name, Bytes: bytes, Path: dest,
	}, nil
}

func exportFileName(ref string, now time.Time) string {
	safe := strings.NewReplacer("/", "_", ":", "_", "@", "_").Replace(ref)
	if len(safe) > exportNameMax {
		safe = safe[len(safe)-exportNameMax:]
	}
	return safe + "-" + now.UTC().Format("20060102T150405Z") + ".tar"
}

func (m *imageManager) pruneExports() {
	entries, err := os.ReadDir(m.exports)
	if err != nil {
		return
	}
	cutoff := m.now().Add(-exportRetention)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		_ = os.Remove(filepath.Join(m.exports, entry.Name()))
	}
}

// ExportPath resolves a download name to a regular file inside the export
// directory. The panel only passes the name it got from Export, but the agent
// checks again.
func (m *imageManager) ExportPath(name string) (string, error) {
	clean, err := m.stateFile(name, m.exports)
	if err != nil {
		return "", err
	}
	return clean, nil
}

// Load imports one archive an image upload committed into the inbox.
func (m *imageManager) Load(ctx context.Context, path string) (protocol.DockerImageLoadResult, error) {
	file, err := m.inboxFile(path)
	if err != nil {
		return protocol.DockerImageLoadResult{}, err
	}
	defer os.Remove(file)
	out, err := m.client.LoadImage(ctx, file)
	if err != nil {
		return protocol.DockerImageLoadResult{}, err
	}
	return out, nil
}

// inboxFile is the build/load path guard: a regular file directly under the
// inbox and not one of the manager's hidden staging files. The staging names
// start with "." so a half-received context can never be built.
func (m *imageManager) inboxFile(raw string) (string, error) {
	clean, err := m.stateFile(raw, m.inbox)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(filepath.Base(clean), ".") {
		return "", dockerctl.Coded(protocol.CodeDockerRequestInvalid, "文件不在镜像收件目录内")
	}
	return clean, nil
}

// stateFile accepts only a regular file directly under dir.
func (m *imageManager) stateFile(raw, dir string) (string, error) {
	clean := filepath.Clean(strings.TrimSpace(raw))
	if clean == "" || clean == "." {
		return "", dockerctl.Coded(protocol.CodeDockerRequestInvalid, "文件路径为空")
	}
	if filepath.Dir(clean) != filepath.Clean(dir) {
		return "", dockerctl.Coded(protocol.CodeDockerRequestInvalid, "文件不在面板目录内")
	}
	info, err := os.Lstat(clean)
	if err != nil || !info.Mode().IsRegular() {
		return "", dockerctl.Coded(protocol.CodeDockerError, "文件不存在")
	}
	if info.Size() > 4<<30 {
		return "", dockerctl.Coded(protocol.CodeDockerError, "文件超过 4 GiB")
	}
	return clean, nil
}
