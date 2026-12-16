package agentcore

// Compose updates (P10 T2): pull-and-up, force recreate, restart and a bounded
// file backup. Each method reuses composeManager.run, so every compose command
// still gets the fixed --project-directory/--project-name/--file prefix and the
// same 10-minute ceiling. The panel names a project, never a command line.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

const (
	// composeBackupLimit bounds one backup's total bytes (P10 T2 shipped an
	// 8 MiB backup). The files are small by construction — the compose
	// surface stores at most composeFileLimit (128 KiB) plus an .env — but a
	// custom project directory is operator-writable, so the ceiling stays the
	// product's 8 MiB backup bound instead of the smaller storage bound.
	composeBackupLimit = 8 << 20
)

// composeBackupLimitText is the human label of composeBackupLimit. Both
// oversize errors quote it, so the message cannot drift from the bound again
// (P11 review R2: the constant was 8 KiB while the text promised 8 MiB).
var composeBackupLimitText = fmt.Sprintf("%d MiB", composeBackupLimit>>20)

// composeBackupFiles are the only files the backup copies. The panel never
// follows a symlink and never copies an arbitrary file from the directory.
var composeBackupFiles = []string{"compose.yaml", ".env", "docker-compose.override.yml", "compose.override.yaml"}

// Pull updates the tags the file names and only then recreates. A failed pull
// returns before up, so a typo'd tag leaves the running stack untouched.
func (m *composeManager) Pull(ctx context.Context, project string) (protocol.DockerComposeSaveResult, error) {
	name, path, err := m.locateExisting(ctx, project)
	if err != nil {
		return protocol.DockerComposeSaveResult{}, err
	}
	services, _ := m.servicesOf(ctx, name)
	out := protocol.DockerComposeSaveResult{
		Project: name, ProjectDir: filepath.Dir(path), Path: path, Services: services,
	}
	log, err := m.run(ctx, name, "pull")
	out.Output = log
	if err != nil {
		return out, fmt.Errorf("compose pull 失败：%w", err)
	}
	out.Pulled = true
	upLog, err := m.run(ctx, name, "up", "-d", "--remove-orphans")
	out.Output = joinComposeOutput(log, upLog)
	out.Started = true
	if err != nil {
		return out, fmt.Errorf("compose up 失败：%w", err)
	}
	return out, nil
}

// Rebuild recreates every service from the images already on the host. The
// confirmation repeats the project name; a mismatch is refused before the CLI.
func (m *composeManager) Rebuild(ctx context.Context, project, confirm string) (protocol.DockerComposeSaveResult, error) {
	name, path, err := m.locateExisting(ctx, project)
	if err != nil {
		return protocol.DockerComposeSaveResult{}, err
	}
	if strings.TrimSpace(confirm) != name {
		return protocol.DockerComposeSaveResult{}, dockerctl.Coded(protocol.CodeDockerConfirmInvalid,
			"请准确输入 Compose 项目名确认重建")
	}
	services, _ := m.servicesOf(ctx, name)
	log, err := m.run(ctx, name, "up", "-d", "--force-recreate", "--remove-orphans")
	out := protocol.DockerComposeSaveResult{
		Project: name, ProjectDir: filepath.Dir(path), Path: path, Services: services, Started: true,
		Recreated: services, Output: log,
	}
	if err != nil {
		return out, fmt.Errorf("compose 重建失败：%w", err)
	}
	return out, nil
}

// Restart restarts the project's containers without recreating them: data and
// container identity stay, only the processes restart.
func (m *composeManager) Restart(ctx context.Context, project string) (protocol.DockerComposeSaveResult, error) {
	name, path, err := m.locateExisting(ctx, project)
	if err != nil {
		return protocol.DockerComposeSaveResult{}, err
	}
	services, _ := m.servicesOf(ctx, name)
	log, err := m.run(ctx, name, "restart")
	out := protocol.DockerComposeSaveResult{
		Project: name, ProjectDir: filepath.Dir(path), Path: path, Services: services,
		Started: true, Output: log,
	}
	if err != nil {
		return out, fmt.Errorf("compose restart 失败：%w", err)
	}
	return out, nil
}

// Backup copies compose.yaml and the optional env/override files into the
// agent's own Docker backup tree (<root>/docker/backups/compose/<project>/).
// The destination is built here, never supplied by the panel; the directory is
// 0750 and every file 0600 because .env may hold secrets.
func (m *composeManager) Backup(ctx context.Context, project string) (protocol.DockerComposeBackup, error) {
	name, file, err := m.locateExisting(ctx, project)
	if err != nil {
		return protocol.DockerComposeBackup{}, err
	}
	srcDir := filepath.Dir(file)
	at := time.Now().UTC()
	dir := filepath.Join(m.layout.ComposeBackupsRoot(), name, at.Format(time.RFC3339Nano))
	if err := os.MkdirAll(filepath.Dir(dir), 0o750); err != nil {
		return protocol.DockerComposeBackup{}, dockerctl.Coded(protocol.CodeDockerError,
			"创建备份目录失败："+err.Error())
	}
	created, err := createBackupDir(dir)
	if err != nil {
		return protocol.DockerComposeBackup{}, dockerctl.Coded(protocol.CodeDockerError,
			"创建备份目录失败："+err.Error())
	}
	dir = created
	out := protocol.DockerComposeBackup{Project: name, Path: dir, At: at}
	var total int64
	for _, base := range composeBackupFiles {
		raw, err := readBackupFile(filepath.Join(srcDir, base))
		if err != nil {
			return protocol.DockerComposeBackup{}, err
		}
		if raw == nil {
			continue
		}
		total += int64(len(raw))
		if total > composeBackupLimit {
			return protocol.DockerComposeBackup{}, dockerctl.Coded(protocol.CodeDockerComposeInvalid,
				"compose 备份超过 "+composeBackupLimitText)
		}
		if err := writeBackupFile(filepath.Join(dir, base), raw); err != nil {
			return protocol.DockerComposeBackup{}, err
		}
		out.Files = append(out.Files, base)
		out.Bytes += int64(len(raw))
	}
	if len(out.Files) == 0 {
		return protocol.DockerComposeBackup{}, dockerctl.Coded(protocol.CodeDockerComposeNotFound,
			"项目没有可备份的 compose 文件")
	}
	return out, nil
}

// locateExisting is locate plus "the file must exist": an update action on a
// project the panel does not store is a 404, not a CLI error.
func (m *composeManager) locateExisting(ctx context.Context, project string) (string, string, error) {
	name, path, err := m.locate(ctx, project)
	if err != nil {
		return "", "", err
	}
	if _, err := os.Stat(path); err != nil {
		return "", "", dockerctl.Coded(protocol.CodeDockerComposeNotFound,
			"项目 "+name+" 没有面板管理的 compose 文件，先保存或应用一份")
	}
	return name, path, nil
}

func (m *composeManager) servicesOf(ctx context.Context, project string) ([]string, error) {
	dir, _, err := m.projectDir(ctx, project)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(filepath.Join(dir, composeFileName))
	if err != nil {
		return nil, err
	}
	return composeServices(string(raw), m.policy(dir))
}

// createBackupDir makes a fresh directory. A same-nanosecond retry gets a
// numeric suffix instead of overwriting the previous backup.
func createBackupDir(dir string) (string, error) {
	for i := 0; i < 100; i++ {
		candidate := dir
		if i > 0 {
			candidate = fmt.Sprintf("%s-%d", dir, i)
		}
		if err := os.Mkdir(candidate, 0o750); err == nil {
			return candidate, nil
		} else if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", errors.New("too many backups in the same instant")
}

// readBackupFile returns nil for an absent optional file. A symlink is refused:
// the backup must copy the panel's own file, not its target.
func readBackupFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, dockerctl.Coded(protocol.CodeDockerError, "读取备份源失败："+err.Error())
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, dockerctl.Coded(protocol.CodeDockerComposeInvalid, "备份源不是普通文件："+filepath.Base(path))
	}
	if info.Size() > composeBackupLimit {
		return nil, dockerctl.Coded(protocol.CodeDockerComposeInvalid, "备份源超过 "+composeBackupLimitText)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, dockerctl.Coded(protocol.CodeDockerError, "读取备份源失败")
	}
	return raw, nil
}

func writeBackupFile(path string, raw []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return dockerctl.Coded(protocol.CodeDockerError, "写入备份失败："+err.Error())
	}
	defer f.Close()
	if _, err := f.Write(raw); err != nil {
		return dockerctl.Coded(protocol.CodeDockerError, "写入备份失败")
	}
	return nil
}

// joinComposeOutput keeps both command tails without doubling the 8 KiB bound.
func joinComposeOutput(first, second string) string {
	if first == "" {
		return second
	}
	if second == "" {
		return first
	}
	out := first + "\n" + second
	if len(out) > composeOutputLimit {
		out = "…" + out[len(out)-composeOutputLimit:]
	}
	return out
}
