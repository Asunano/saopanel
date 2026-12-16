package dockerbackup

// P12-3 preflight. Nothing is written until every finding is known: the
// target project directory, each named volume, each image tag, each bind path,
// the source architecture and the host ports the compose file publishes. A
// conflict is reported, never resolved silently; only the volume policy lets
// the caller choose "skip", and that choice is recorded.

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// RestoreOptions is the caller's choice for one import.
type RestoreOptions struct {
	// Project overrides the manifest project name (the only conflict escape:
	// the bundle is restored under a new name).
	Project      string
	Start        bool
	VolumePolicy string
	// PortOverrides rewrites published host ports of the restored compose
	// files. The archive is never modified.
	PortOverrides []protocol.DockerBackupPortOverride
	// UID/GID force the ownership of restored data; the two lists do it for
	// one bind or volume. Nil keeps the bundle's own value.
	UID             *int
	GID             *int
	BindOwnership   []protocol.DockerBackupPathOwnership
	VolumeOwnership []protocol.DockerBackupPathOwnership
}

// RestoreDocker is the Engine subset a restore needs. dockerctl.Client
// implements it; tests use a fixture.
type RestoreDocker interface {
	LoadImage(ctx context.Context, path string) (protocol.DockerImageLoadResult, error)
	InspectImage(ctx context.Context, reference string) (dockerctl.ImageInfo, error)
	InspectVolume(ctx context.Context, name string) (protocol.DockerVolume, error)
	CreateVolume(ctx context.Context, name string) (protocol.DockerVolume, error)
	RemoveVolume(ctx context.Context, name, confirm string, force bool) (protocol.DockerVolumeRemoveResult, error)
}

// Restorer restores validated bundles into one agent. ProjectRoot is the
// compose tree; ComposeUp is the optional `up -d` seam.
type Restorer struct {
	Docker      RestoreDocker
	ProjectRoot string
	ComposeUp   func(ctx context.Context, dir, project string) (string, error)
	// ComposeDown removes what a failed ComposeUp left behind (`down
	// --remove-orphans`, never -v). Optional: nil keeps the old behaviour.
	ComposeDown func(ctx context.Context, dir, project string) error
	// Forget undoes Persist for a restore that rolled back. Optional.
	Forget func(ctx context.Context, project string) error
	// Persist records the restored project's directory. Optional.
	Persist func(ctx context.Context, project, dir string) error
	// ProjectExists answers whether a compose project is already known to the
	// agent (a persisted custom directory, for example). Optional.
	ProjectExists func(ctx context.Context, project string) (bool, error)

	Arch      string
	DiskFree  func(path string) (int64, error)
	PortProbe func(ip string, port int, proto string) error
	Limits    Limits
}

func (r *Restorer) nowArch() string {
	if arch := normalizeArch(r.Arch); arch != "" {
		return arch
	}
	return normalizeArch(runtime.GOARCH)
}

func normalizeArch(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "amd64", "x86_64", "x86-64":
		return "amd64"
	case "arm64", "aarch64", "armv8":
		return "arm64"
	case "arm", "armv7", "armv7l", "armhf":
		return "arm"
	case "386", "i386", "i686", "x86":
		return "386"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

// preflight resolves the request and collects every conflict. A volume the
// caller chose to skip is not a conflict; everything else is. The plan is
// returned even when it found conflicts, so the answer still says which ports
// the bundle publishes.
func (r *Restorer) preflight(ctx context.Context, bundle Bundle,
	project, dir string, opt RestoreOptions) (restorePlan,
	[]protocol.DockerBackupConflict, error) {
	plan, err := buildPlan(bundle, opt)
	if err != nil {
		return restorePlan{}, nil, err
	}
	conflicts, err := r.pathConflicts(ctx, bundle, project, dir, opt)
	if err != nil {
		return plan, nil, err
	}
	return plan, append(conflicts, r.portFindings(plan)...), nil
}

// pathConflicts checks everything the restore would write except the ports:
// the project directory and mapping, each bind target, each volume and each
// image tag.
func (r *Restorer) pathConflicts(ctx context.Context, bundle Bundle,
	project, dir string, opt RestoreOptions) ([]protocol.DockerBackupConflict, error) {
	var conflicts []protocol.DockerBackupConflict
	conflicts = append(conflicts, archConflicts(bundle.Manifest, r.nowArch())...)
	if _, err := os.Lstat(dir); err == nil {
		conflicts = append(conflicts, describeConflict("project", project,
			"目标项目目录已存在："+dir))
	}
	if r.ProjectExists != nil {
		exists, err := r.ProjectExists(ctx, project)
		if err != nil {
			return nil, err
		}
		if exists {
			conflicts = append(conflicts, describeConflict("project", project,
				"同名 Compose 项目已存在"))
		}
	}
	conflicts = append(conflicts, bindConflicts(bundle.Manifest, dir)...)
	volumeConflicts, err := r.volumeConflicts(ctx, bundle.Manifest, opt)
	if err != nil {
		return nil, err
	}
	conflicts = append(conflicts, volumeConflicts...)
	imageConflicts, err := r.imageConflicts(ctx, bundle.Manifest)
	if err != nil {
		return nil, err
	}
	return append(conflicts, imageConflicts...), nil
}

// bindConflicts reports a bind target that already exists: a restore never
// merges into or overwrites an existing tree.
func bindConflicts(manifest protocol.DockerBackupManifest,
	dir string) []protocol.DockerBackupConflict {
	var conflicts []protocol.DockerBackupConflict
	for _, bind := range manifest.Binds {
		rel, ok := bindRestoreRel(bind)
		if !ok {
			conflicts = append(conflicts, describeConflict("bind", bind.Source,
				"bind 归档前缀无效"))
			continue
		}
		target := filepath.Join(dir, filepath.FromSlash(rel))
		if _, err := os.Lstat(target); err == nil {
			conflicts = append(conflicts, describeConflict("bind", bind.Source,
				"bind 目标已存在："+target))
		}
	}
	return conflicts
}

func (r *Restorer) volumeConflicts(ctx context.Context, manifest protocol.DockerBackupManifest,
	opt RestoreOptions) ([]protocol.DockerBackupConflict, error) {
	var out []protocol.DockerBackupConflict
	for _, volume := range manifest.Volumes {
		existing, err := r.Docker.InspectVolume(ctx, volume.Name)
		if err != nil {
			if dockerctl.CodeOf(err) == protocol.CodeDockerContainerNotFound {
				continue
			}
			return nil, err
		}
		if opt.VolumePolicy == protocol.DockerBackupVolumeSkip {
			continue
		}
		detail := "卷已存在：" + existing.Name
		if strings.TrimSpace(existing.Driver) != "" {
			detail += "（driver=" + existing.Driver + "）"
		}
		out = append(out, describeConflict("volume", volume.Name, detail))
	}
	return out, nil
}

func (r *Restorer) imageConflicts(ctx context.Context,
	manifest protocol.DockerBackupManifest) ([]protocol.DockerBackupConflict, error) {
	var out []protocol.DockerBackupConflict
	for _, image := range manifest.Images {
		refs := append([]string{image.Ref}, image.Refs...)
		for _, ref := range refs {
			info, err := r.Docker.InspectImage(ctx, ref)
			if err != nil {
				if dockerctl.CodeOf(err) == protocol.CodeDockerImageNotFound {
					continue
				}
				return nil, err
			}
			if sameImageID(info.ID, image.ID) {
				continue
			}
			out = append(out, describeConflict("image", ref,
				"镜像 tag 已指向另一个镜像："+shortID(info.ID)))
		}
	}
	return out, nil
}

func sameImageID(left, right string) bool {
	left = strings.TrimPrefix(strings.TrimSpace(left), "sha256:")
	right = strings.TrimPrefix(strings.TrimSpace(right), "sha256:")
	return left != "" && left == right
}

func shortID(id string) string {
	id = strings.TrimPrefix(strings.TrimSpace(id), "sha256:")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// portConflicts probes every published address once. The answer names the
// service and file that publish it, carries the mapping, and names the one
// request field that can move it.
func (r *Restorer) portConflicts(ports []hostPort) []protocol.DockerBackupConflict {
	if r.PortProbe == nil {
		return nil
	}
	var out []protocol.DockerBackupConflict
	index := map[string]int{}
	for _, port := range ports {
		key := formatHostPort(port)
		if at, seen := index[key]; seen {
			out[at].Ports = append(out[at].Ports, mappingOf(port))
			continue
		}
		if err := r.PortProbe(port.IP, port.Number, port.Proto); err != nil {
			index[key] = len(out)
			out = append(out, protocol.DockerBackupConflict{
				Kind: "port", Name: key, Detail: describePortConflict(port),
				Ports: []protocol.DockerBackupPortMapping{mappingOf(port)},
			})
		}
	}
	return out
}

func mappingOf(port hostPort) protocol.DockerBackupPortMapping {
	return protocol.DockerBackupPortMapping{File: port.File, Service: port.Service,
		Host: bindAddress(port.IP), Port: port.Number, Proto: port.Proto,
		Container: port.Container, Raw: port.Raw}
}

func describePortConflict(port hostPort) string {
	if port.Service == "" {
		return "目标主机端口已被占用"
	}
	if port.Overridden {
		return "port_overrides 改写后的端口已被占用：服务 " + port.Service + " " +
			formatHostPort(port) + "；请换一个 new 端口"
	}
	return "服务 " + port.Service + " 在 " + port.File + " 发布 " + port.Raw +
		"（" + formatHostPort(port) + "）已被占用；可用 port_overrides 改写"
}

// archConflicts compares the bundle's source architecture (and every image
// platform) with the agent's. Cross-architecture restore is refused, not
// converted: the plan explicitly excludes image re-platforming.
func archConflicts(manifest protocol.DockerBackupManifest, arch string) []protocol.DockerBackupConflict {
	var out []protocol.DockerBackupConflict
	if normalizeArch(manifest.Source.Arch) != arch {
		out = append(out, describeConflict("arch", manifest.Source.Arch,
			"备份源架构 "+manifest.Source.Arch+" 与本机架构 "+arch+" 不一致，不支持跨架构恢复"))
	}
	for _, image := range manifest.Images {
		if !platformMatches(image.Platform, arch) {
			out = append(out, describeConflict("arch", image.Ref,
				"镜像平台 "+image.Platform+" 与本机架构 "+arch+" 不一致"))
		}
	}
	return out
}

// platformMatches accepts "linux/amd64" and "linux/arm64/v8". An absent
// platform is not a conflict: the load step verifies it against Docker.
func platformMatches(platform, arch string) bool {
	platform = strings.TrimSpace(platform)
	if platform == "" {
		return true
	}
	parts := strings.Split(platform, "/")
	if len(parts) < 2 {
		return false
	}
	if parts[0] != "linux" {
		return false
	}
	return normalizeArch(parts[1]) == arch
}
