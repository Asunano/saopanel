package dockerbackup

// P12 standalone container export: image + data + reconstructable config. The
// container is inspected raw, a temporary Compose project is synthesized from
// that inspect, and the existing project exporter packages the generated
// project. No new restore path exists: the archive imports through the normal
// bundle restore and Compose recreates the container with container_name.
//
// Stop/start uses the Engine lifecycle calls, not Docker CLI, and only touches
// the one container. The environment is raw by design (it is needed to rebuild
// the container) and is never logged.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// ContainerDockerAPI is the Engine subset a container export needs.
type ContainerDockerAPI interface {
	DockerAPI
	InspectContainerBackup(ctx context.Context, id string) (dockerctl.ContainerBackupSpec, error)
	Lifecycle(ctx context.Context, action, id string) (protocol.DockerContainerAction, error)
}

// ContainerExporter writes standalone-container bundles. BackupRoot is the
// agent-owned containers tree; no caller supplies a destination path.
type ContainerExporter struct {
	Docker        ContainerDockerAPI
	BackupRoot    string
	Now           func() time.Time
	Hostname      string
	PanelVersion  string
	Arch          string
	DockerVersion func(context.Context) (string, error)
}

// writer borrows the project exporter's helpers. The project export itself is
// untouched; only its staging and publishing functions are reused.
func (e *ContainerExporter) writer() *Exporter {
	return &Exporter{
		Docker: e.Docker, BackupRoot: e.BackupRoot, Now: e.Now,
		Hostname: e.Hostname, PanelVersion: e.PanelVersion, Arch: e.Arch,
		DockerVersion: e.DockerVersion,
	}
}

// ExportContainer packages one container. opts.Stop defaults to true on the
// wire: the container is stopped before bind/volume data is read and started
// again after the archive is published when it was running.
func (e *ContainerExporter) ExportContainer(ctx context.Context, container string,
	opts ExportOptions) (out Result, err error) {
	spec, err := e.inspectContainer(ctx, container)
	if err != nil {
		return Result{}, err
	}
	name, err := validProject(spec.Name)
	if err != nil {
		return Result{}, err
	}
	restart, consistency, err := e.quiesceContainer(ctx, spec, opts.Stop)
	if err != nil {
		return Result{}, err
	}
	defer restart(&out, &err)
	return e.writeContainerBundle(ctx, spec, name, opts, consistency)
}

// ArchivePath resolves one generated container archive for download.
func (e *ContainerExporter) ArchivePath(container, name string) (string, error) {
	ref, err := validProject(container)
	if err != nil {
		return "", err
	}
	return e.writer().ArchivePath(ref, name)
}

func (e *ContainerExporter) inspectContainer(ctx context.Context,
	container string) (dockerctl.ContainerBackupSpec, error) {
	if e.Docker == nil {
		return dockerctl.ContainerBackupSpec{},
			dockerctl.Coded(protocol.CodeDockerUnavailable, "Docker 后端未初始化")
	}
	ref, err := dockerctl.NormalizeContainerRef(container)
	if err != nil {
		return dockerctl.ContainerBackupSpec{}, err
	}
	spec, err := e.Docker.InspectContainerBackup(ctx, ref)
	if err != nil {
		return dockerctl.ContainerBackupSpec{}, err
	}
	if strings.TrimSpace(spec.Name) == "" {
		return dockerctl.ContainerBackupSpec{}, invalid("容器缺少名称，无法导出")
	}
	if _, err := dockerctl.NormalizeImageRef(spec.Image); err != nil {
		return dockerctl.ContainerBackupSpec{},
			dockerctl.Coded(protocol.CodeDockerImageInvalid, "容器镜像引用无效")
	}
	return spec, nil
}

// quiesceContainer stops one container before data is read. A stop failure
// aborts before any archive; a partial stop is rolled back with a best-effort
// start.
func (e *ContainerExporter) quiesceContainer(ctx context.Context,
	spec dockerctl.ContainerBackupSpec, stop bool) (exportRestart, exportConsistency, error) {
	consistency := exportConsistency{consistent: !spec.Running}
	if !stop || !spec.Running {
		return noRestart, consistency, nil
	}
	if err := e.stopContainer(ctx, spec.ID); err != nil {
		_ = e.startContainer(spec.ID)
		return nil, exportConsistency{},
			coded(err, "停止容器失败，导出已中止")
	}
	return func(out *Result, err *error) {
		if restartErr := e.startContainer(spec.ID); restartErr != nil {
			*err = restartFailure(out, *err, restartErr)
		}
	}, exportConsistency{consistent: true, wasRunning: true}, nil
}

func restartFailure(out *Result, current error, restartErr error) error {
	if current != nil {
		return fmt.Errorf("%w；容器重新启动失败：%v", current, restartErr)
	}
	if out.Name != "" {
		return coded(restartErr, "备份已生成 "+out.Name+"，但容器重新启动失败")
	}
	return coded(restartErr, "导出失败，且容器重新启动失败")
}

func (e *ContainerExporter) stopContainer(ctx context.Context, id string) error {
	_, err := e.Docker.Lifecycle(ctx, protocol.DockerActionStop, id)
	return err
}

func (e *ContainerExporter) startContainer(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), dockerBackupRestartTimeout)
	defer cancel()
	_, err := e.Docker.Lifecycle(ctx, protocol.DockerActionStart, id)
	return err
}

type stagedContainerProject struct {
	compose     composeInputs
	plan        composePlan
	projectDir  string
	warnings    []string
	unsupported []string
}

func (e *ContainerExporter) writeContainerBundle(ctx context.Context,
	spec dockerctl.ContainerBackupSpec, name string, opts ExportOptions,
	consistency exportConsistency) (Result, error) {
	writer := e.writer()
	backupDir, err := writer.projectBackupDir(name)
	if err != nil {
		return Result{}, err
	}
	if err := os.MkdirAll(backupDir, 0o750); err != nil {
		return Result{}, coded(err, "创建备份目录失败")
	}
	staging, err := os.MkdirTemp(backupDir, ".staging-")
	if err != nil {
		return Result{}, coded(err, "创建备份暂存目录失败")
	}
	defer os.RemoveAll(staging)
	staged, err := e.stageContainerProject(ctx, staging, spec, name)
	if err != nil {
		return Result{}, err
	}
	return e.packageContainerBundle(ctx, writer, backupDir, staging, spec, name,
		opts, consistency, staged)
}

func (e *ContainerExporter) stageContainerProject(ctx context.Context, staging string,
	spec dockerctl.ContainerBackupSpec, name string) (stagedContainerProject, error) {
	projectDir := filepath.Join(staging, "project")
	if err := os.Mkdir(projectDir, 0o700); err != nil {
		return stagedContainerProject{}, coded(err, "创建临时项目目录失败")
	}
	staged := stagedContainerProject{projectDir: projectDir}
	body, err := prepareContainerProject(ctx, projectDir, spec,
		&staged.warnings, &staged.unsupported)
	if err != nil {
		return stagedContainerProject{}, err
	}
	plan, err := parseComposePlan(string(body), name)
	if err != nil {
		return stagedContainerProject{}, err
	}
	staged.plan = plan
	staged.compose = composeInputs{
		files:       []composeFile{{Name: composeMainFile, Content: body}},
		composeBody: string(body),
	}
	staged.warnings = append(staged.warnings, plan.warnings...)
	staged.unsupported = append(staged.unsupported, plan.unsupported...)
	return staged, nil
}

func (e *ContainerExporter) packageContainerBundle(ctx context.Context, writer *Exporter,
	backupDir, staging string, spec dockerctl.ContainerBackupSpec, name string,
	opts ExportOptions, consistency exportConsistency, staged stagedContainerProject) (Result, error) {
	images, err := writer.exportImages(ctx, staging, staged.plan.images)
	if err != nil {
		return Result{}, err
	}
	volumes, err := writer.exportVolumes(ctx, staging, staged.plan.volumes,
		&staged.warnings, &staged.unsupported)
	if err != nil {
		return Result{}, err
	}
	binds, err := writer.exportBinds(ctx, staged.projectDir, staged.plan.binds,
		&staged.warnings, &staged.unsupported)
	if err != nil {
		return Result{}, err
	}
	if err := checkBundleEntries(staged.compose.files, images, volumes, binds,
		maxBundleEntries); err != nil {
		return Result{}, err
	}
	staged.warnings = append(staged.warnings,
		containerBundleNotes(spec, consistency, opts.Password != "")...)
	manifest, err := writer.buildManifest(ctx, name, "", staged.compose, staged.plan,
		images, volumes, binds, staged.warnings, staged.unsupported, consistency.consistent)
	if err != nil {
		return Result{}, err
	}
	manifest.Kind = protocol.DockerBackupKindContainer
	manifest.ContainerName = spec.Name
	body, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return Result{}, coded(err, "生成 manifest 失败")
	}
	body = append(body, '\n')
	return writer.publish(ctx, backupDir, staged.compose.files, images, volumes, binds,
		body, manifest, opts.Password)
}

func containerBundleNotes(spec dockerctl.ContainerBackupSpec,
	consistency exportConsistency, encrypted bool) []string {
	var out []string
	switch {
	case consistency.consistent && consistency.wasRunning:
		out = append(out,
			"导出期间已停止容器；卷和 bind 数据保持一致，导出完成后容器会重新启动")
	case consistency.consistent:
		out = append(out, "容器导出时未运行；卷和 bind 数据保持一致")
	default:
		out = append(out,
			"在线导出：未停止容器，卷和 bind 数据可能与运行中的服务不一致")
	}
	out = append(out,
		"不包含容器内存、进程状态或可写层（未使用 docker commit）",
		"包含容器环境变量（未脱敏），可能含明文密码；归档下载仅限管理员")
	if encrypted {
		out = append(out, "归档已使用密码加密，导入时需要同一密码")
	}
	if project := spec.Config.Labels["com.docker.compose.project"]; project != "" {
		out = append(out,
			"该容器属于 Compose 项目 "+project+"；本包按独立容器方式重建")
	}
	return out
}
