package dockerbackup

// Export is the P12-1 orchestration: resolve a backed-up compose tree, stage
// images and named volumes, walk relative binds, write manifest.json and then
// stream one tar.gz. It writes only under BackupRoot; all names are validated
// here and every entry name is checked again by the archive writer.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

const (
	maxComposeSideFile = 1 << 20
	composeMainFile    = "compose.yaml"
	dotEnvFile         = ".env"
)

var composeSideFiles = []string{
	composeMainFile, dotEnvFile, "docker-compose.override.yml", "compose.override.yaml",
}

// DockerAPI is the Engine subset the exporter needs. dockerctl.Client
// implements it; tests use a small fixture.
type DockerAPI interface {
	InspectImage(ctx context.Context, reference string) (dockerctl.ImageInfo, error)
	ExportImage(ctx context.Context, reference, dest string) (int64, error)
	InspectVolume(ctx context.Context, name string) (protocol.DockerVolume, error)
}

// ComposeControl is the existing compose manager's stop/start pair, narrowed to
// what a consistent export needs. StopProject reports whether the project had
// running containers; only then does the exporter restart it. Implementations
// must address one project (--project-name), never unrelated containers.
type ComposeControl interface {
	StopProject(ctx context.Context, project string) (running bool, err error)
	StartProject(ctx context.Context, project string) error
}

// ExportOptions is the optional half of an export. The zero value keeps the
// historical online export; the HTTP surface defaults Stop to true.
type ExportOptions struct {
	// Password non-empty wraps the finished tar.gz with EncryptArchive and
	// publishes <timestamp>.tar.gz.enc. The password is never written to the
	// manifest, the archive or the result.
	Password string
	// Stop stops the compose project before reading files, volumes and binds,
	// then starts it again after the archive is published if it was running.
	Stop bool
}

// Exporter is one node's bundle writer. BackupRoot is the agent-owned project
// backup tree; no caller supplies a destination path.
type Exporter struct {
	Docker        DockerAPI
	Compose       ComposeControl
	BackupRoot    string
	Now           func() time.Time
	Hostname      string
	PanelVersion  string
	Arch          string
	DockerVersion func(context.Context) (string, error)
}

// Result is the agent-side export result. Archive is local detail; the API
// answer carries only Name, Bytes, SHA256, Encrypted and the manifest.
type Result struct {
	Name      string
	Archive   string
	Bytes     int64
	SHA256    string
	Encrypted bool
	Manifest  protocol.DockerBackupManifest
}

// Export packages one panel-managed compose project. It is synchronous. With
// opts.Stop it stops only this compose project before reading the compose
// files, volumes and binds, and restarts it after publishing the archive when
// it was running. A failed stop aborts the export before any archive write;
// the manifest's consistent flag then says whether the project was quiescent.
func (e *Exporter) Export(ctx context.Context, project, projectDir string,
	opts ExportOptions) (out Result, err error) {
	name, dir, err := e.exportTarget(project, projectDir, opts.Stop)
	if err != nil {
		return Result{}, err
	}
	restart, consistency, err := e.quiesce(ctx, name, opts.Stop)
	if err != nil {
		return Result{}, err
	}
	defer restart(&out, &err)
	return e.writeBundle(ctx, name, dir, opts, consistency)
}

// exportTarget validates everything that can fail without touching the daemon
// or the project: the project name, the Docker backend, the project directory
// and, when a stop is requested, the compose controller.
func (e *Exporter) exportTarget(project, projectDir string, stop bool) (string, string, error) {
	name, err := validProject(project)
	if err != nil {
		return "", "", err
	}
	if e.Docker == nil {
		return "", "", coded(nil, "Docker 后端未初始化")
	}
	dir, err := canonicalProjectDir(projectDir)
	if err != nil {
		return "", "", err
	}
	if stop && e.Compose == nil {
		return "", "", coded(nil, "Compose 管理后端未初始化，无法停止项目")
	}
	return name, dir, nil
}

// writeBundle reads the project and publishes one archive. The project is
// already stopped (or known quiescent) when this runs, and the caller's defer
// restarts it after this returns.
func (e *Exporter) writeBundle(ctx context.Context, name, dir string, opts ExportOptions,
	consistency exportConsistency) (Result, error) {
	compose, err := readComposeInputs(dir, name)
	if err != nil {
		return Result{}, err
	}
	plan, err := parseComposePlan(string(compose.composeBody), name)
	if err != nil {
		return Result{}, err
	}
	backupDir, err := e.projectBackupDir(name)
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

	warnings, unsupported := bundleNotes(plan, compose.envPresent,
		consistency.consistent, consistency.wasRunning, opts.Password != "")

	images, err := e.exportImages(ctx, staging, plan.images)
	if err != nil {
		return Result{}, err
	}
	volumes, err := e.exportVolumes(ctx, staging, plan.volumes, &warnings, &unsupported)
	if err != nil {
		return Result{}, err
	}
	binds, err := e.exportBinds(ctx, dir, plan.binds, &warnings, &unsupported)
	if err != nil {
		return Result{}, err
	}
	if err := checkBundleEntries(compose.files, images, volumes, binds, maxBundleEntries); err != nil {
		return Result{}, err
	}
	manifest, err := e.buildManifest(ctx, name, dir, compose, plan, images, volumes, binds,
		warnings, unsupported, consistency.consistent)
	if err != nil {
		return Result{}, err
	}
	body, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return Result{}, coded(err, "生成 manifest 失败")
	}
	body = append(body, '\n')
	return e.publish(ctx, backupDir, compose.files, images, volumes, binds, body, manifest,
		opts.Password)
}

type composeInputs struct {
	files       []composeFile
	composeBody string
	envPresent  bool
}

func canonicalProjectDir(raw string) (string, error) {
	dir := strings.TrimSpace(raw)
	if dir == "" || !filepath.IsAbs(dir) {
		return "", invalid("项目目录必须是绝对路径")
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return "", dockerctl.Coded(protocol.CodeDockerComposeNotFound, "Compose 项目目录不存在")
		}
		return "", coded(err, "读取 Compose 项目目录失败")
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", dockerctl.Coded(protocol.CodeDockerComposeNotFound, "Compose 项目目录不存在")
	}
	return filepath.Clean(resolved), nil
}

func readComposeInputs(dir, project string) (composeInputs, error) {
	out := composeInputs{}
	for _, name := range composeSideFiles {
		path := filepath.Join(dir, name)
		raw, present, err := readRegularFile(path, maxComposeSideFile)
		if err != nil {
			return composeInputs{}, err
		}
		if !present {
			if name == composeMainFile {
				return composeInputs{}, dockerctl.Coded(protocol.CodeDockerComposeNotFound,
					"项目 "+project+" 没有 compose.yaml")
			}
			continue
		}
		out.files = append(out.files, composeFile{Name: name, Content: raw})
		if name == composeMainFile {
			out.composeBody = string(raw)
		}
		if name == dotEnvFile {
			out.envPresent = true
		}
	}
	if out.composeBody == "" {
		return composeInputs{}, dockerctl.Coded(protocol.CodeDockerComposeNotFound,
			"项目 "+project+" 没有 compose.yaml")
	}
	return out, nil
}

// readRegularFile returns (nil,false,nil) for an absent optional file and
// refuses a symlink: the bundle copies the panel's file, not its target.
func readRegularFile(path string, limit int64) ([]byte, bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, coded(err, "读取 "+filepath.Base(path)+" 失败")
	}
	if !info.Mode().IsRegular() {
		return nil, false, invalid(filepath.Base(path) + " 不是普通文件")
	}
	if info.Size() > limit {
		return nil, false, invalid(filepath.Base(path) + " 超过 1 MiB")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false, coded(err, "读取 "+filepath.Base(path)+" 失败")
	}
	return raw, true, nil
}
