package dockerbackup

// P12-3 restore orchestration. The order is the plan's: images, volumes,
// binds, compose files, optional up. Every created directory and volume is
// recorded before it is populated, so a failure can remove exactly this run's
// new objects and never a pre-existing one. Images are kept on failure: they
// are reusable and were verified, not created.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// dockerBackupRollbackTimeout bounds the clean-up of one failed restore. Like
// the export restart it is independent of the request context: a cancelled
// request must not leave the objects this run created behind.
const dockerBackupRollbackTimeout = 5 * time.Minute

// Restore validates the preflight and then runs one restore attempt.
func (r *Restorer) Restore(ctx context.Context, bundle Bundle,
	opt RestoreOptions) (protocol.DockerBackupRestoreResult, error) {
	result := protocol.DockerBackupRestoreResult{
		Warnings:    append([]string{}, bundle.Manifest.Warnings...),
		Unsupported: append([]string{}, bundle.Manifest.Unsupported...),
	}
	opt, project, err := r.normalizeRestore(bundle, opt)
	if err != nil {
		return result, err
	}
	dir := filepath.Join(r.ProjectRoot, project)
	result.Project, result.ProjectDir = project, dir
	plan, conflicts, err := r.preflight(ctx, bundle, project, dir, opt)
	result.PublishedPorts = portMappings(plan.ports)
	if err != nil {
		return result, err
	}
	if len(conflicts) > 0 {
		result.Conflicts = conflicts
		return result, conflictError(conflicts)
	}
	run := &restoreRun{r: r, bundle: bundle, opt: opt, plan: plan,
		project: project, dir: dir, result: result}
	if err := run.execute(ctx); err != nil {
		run.rollback(ctx)
		return run.result, err
	}
	return run.result, nil
}

func (r *Restorer) normalizeRestore(bundle Bundle,
	opt RestoreOptions) (RestoreOptions, string, error) {
	if r.Docker == nil || strings.TrimSpace(r.ProjectRoot) == "" {
		return opt, "", coded(nil, "恢复后端未初始化")
	}
	if r.DiskFree != nil {
		if free, err := r.DiskFree(r.ProjectRoot); err == nil && free > 0 &&
			bundle.Bytes+reserveFreeBytes > free {
			return opt, "", dockerctl.Coded(protocol.CodeDockerBackupInvalid,
				"目标磁盘剩余空间不足，无法恢复")
		}
	}
	if !filepath.IsAbs(r.ProjectRoot) {
		return opt, "", coded(nil, "Compose 项目根目录无效")
	}
	if opt.VolumePolicy == "" {
		opt.VolumePolicy = protocol.DockerBackupVolumeReject
	}
	if opt.VolumePolicy != protocol.DockerBackupVolumeReject &&
		opt.VolumePolicy != protocol.DockerBackupVolumeSkip {
		return opt, "", invalid("volume_policy 只能是 reject 或 skip")
	}
	if !validOwnershipID(opt.UID) || !validOwnershipID(opt.GID) {
		return opt, "", invalid("uid/gid 必须是 0-2147483647 的整数")
	}
	project := strings.TrimSpace(opt.Project)
	if project == "" {
		project = bundle.Manifest.Project
	}
	project, err := validProject(project)
	if err != nil {
		return opt, "", err
	}
	return opt, project, nil
}

func conflictError(conflicts []protocol.DockerBackupConflict) error {
	return dockerctl.Coded(protocol.CodeDockerBackupConflict,
		"恢复预检发现 "+itoa(len(conflicts))+" 个冲突，未写入任何数据")
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := make([]byte, 0, 8)
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}

// restoreRun is one attempt and its rollback ledger.
type restoreRun struct {
	r              *Restorer
	bundle         Bundle
	opt            RestoreOptions
	plan           restorePlan
	project, dir   string
	result         protocol.DockerBackupRestoreResult
	createdVolumes []string
	dirCreated     bool
	persisted      bool
	startAttempted bool
}

func (run *restoreRun) execute(ctx context.Context) error {
	if err := run.createProjectDir(); err != nil {
		return err
	}
	if err := run.restoreBinds(ctx); err != nil {
		return err
	}
	if err := run.restoreImages(ctx); err != nil {
		return err
	}
	if err := run.restoreVolumes(ctx); err != nil {
		return err
	}
	if err := run.writeComposeFiles(); err != nil {
		return err
	}
	if err := run.persistProject(ctx); err != nil {
		return err
	}
	return run.startProject(ctx)
}

func (run *restoreRun) createProjectDir() error {
	if err := os.MkdirAll(run.r.ProjectRoot, 0o750); err != nil {
		return coded(err, "创建 Compose 根目录失败")
	}
	if err := os.Mkdir(run.dir, 0o750); err != nil {
		if os.IsExist(err) {
			return conflictError([]protocol.DockerBackupConflict{
				describeConflict("project", run.project, "目标项目目录已存在"),
			})
		}
		return coded(err, "创建项目目录失败")
	}
	run.dirCreated = true
	return nil
}

func (run *restoreRun) persistProject(ctx context.Context) error {
	if run.r.Persist == nil {
		return nil
	}
	if err := run.r.Persist(ctx, run.project, run.dir); err != nil {
		return coded(err, "保存项目目录失败")
	}
	run.persisted = true
	return nil
}

func (run *restoreRun) startProject(ctx context.Context) error {
	if !run.opt.Start {
		return nil
	}
	if run.r.ComposeUp == nil {
		return coded(nil, "未配置 Compose 启动后端，无法执行 up -d")
	}
	run.startAttempted = true
	if _, err := run.r.ComposeUp(ctx, run.dir, run.project); err != nil {
		return coded(err, "compose up 失败")
	}
	run.result.Started = true
	return nil
}

// recordOwnership appends the ownership actually applied to one target.
func (run *restoreRun) recordOwnership(record protocol.DockerBackupRestoreOwnership) {
	run.result.Ownership = append(run.result.Ownership, record)
}

// warnOwnership reports entries whose owner this process could not set. The
// bytes and modes are restored either way, so it is a warning, not a failure.
func (run *restoreRun) warnOwnership(what string, skipped int) {
	if skipped == 0 {
		return
	}
	run.result.Warnings = append(run.result.Warnings,
		"未以 root 运行："+what+" 的 "+itoa(skipped)+" 个条目属主未恢复")
}

// rollback removes only what this run created. It never touches an existing
// directory or volume, and it keeps the loaded images. The clean-up runs on a
// context detached from the request, so a cancelled restore still removes its
// own leftovers. Every step that could not be completed is written to
// RollbackErrors, and RolledBack is true only when nothing is left behind.
func (run *restoreRun) rollback(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dockerBackupRollbackTimeout)
	defer cancel()
	if !run.stopStartedProject(ctx) {
		run.result.RolledBack = false
		return
	}
	dirGone := run.removeProjectDir()
	run.removeCreatedVolumes(ctx)
	run.forgetProject(ctx, dirGone)
	run.result.RolledBack = len(run.result.RollbackErrors) == 0
}

// stopStartedProject undoes a compose up that failed half-way. When that cannot
// be done the clean-up stops here: containers may still be using the project
// directory and the volumes, and removing those under a running container would
// destroy more than this run created.
func (run *restoreRun) stopStartedProject(ctx context.Context) bool {
	if !run.startAttempted || run.r.ComposeDown == nil {
		return true
	}
	if err := run.r.ComposeDown(ctx, run.dir, run.project); err != nil {
		run.result.RollbackErrors = append(run.result.RollbackErrors,
			"compose down 失败，已停止回滚：项目目录、卷和容器保留，需手动清理："+err.Error())
		return false
	}
	return true
}

// removeProjectDir reports whether the directory this run created is gone.
func (run *restoreRun) removeProjectDir() bool {
	if !run.dirCreated {
		return true
	}
	if err := os.RemoveAll(run.dir); err != nil {
		run.result.RollbackErrors = append(run.result.RollbackErrors,
			"删除项目目录失败："+err.Error())
		return false
	}
	return true
}

// removeCreatedVolumes deletes the volumes this run created, newest first. A
// volume the daemon already reports as gone leaves nothing behind.
func (run *restoreRun) removeCreatedVolumes(ctx context.Context) {
	for i := len(run.createdVolumes) - 1; i >= 0; i-- {
		name := run.createdVolumes[i]
		if _, err := run.r.Docker.RemoveVolume(ctx, name, name, true); err != nil &&
			dockerctl.CodeOf(err) != protocol.CodeDockerContainerNotFound {
			run.result.RollbackErrors = append(run.result.RollbackErrors,
				"删除本次创建的卷 "+name+" 失败："+err.Error())
		}
	}
}

// forgetProject undoes the registration Persist wrote, so a retry is not
// blocked by a project whose directory this run has just removed. A directory
// that could not be removed keeps its registration: the panel still knows it.
func (run *restoreRun) forgetProject(ctx context.Context, dirGone bool) {
	if !run.persisted || !dirGone || run.r.Forget == nil {
		return
	}
	if err := run.r.Forget(ctx, run.project); err != nil {
		run.result.RollbackErrors = append(run.result.RollbackErrors,
			"撤销项目登记失败："+err.Error())
	}
}
