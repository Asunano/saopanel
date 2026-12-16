package dockerbackup

// The restore steps, one method per stage. Each records its result before
// returning, so a later failure still reports what had been done and the
// rollback ledger knows exactly what to remove.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// restoreBinds moves each validated bind tree out of the staging area into the
// new project directory, then gives it the ownership the manifest records (or
// the one the caller asked for). The archive prefix decides the target; the
// compose spelling is only reported.
func (run *restoreRun) restoreBinds(_ context.Context) error {
	for _, bind := range run.bundle.Manifest.Binds {
		rel, ok := bindRestoreRel(bind)
		if !ok {
			return invalid("bind 归档前缀无效：" + bind.Archive)
		}
		source := filepath.Join(run.bundle.ExtractDir, filepath.FromSlash(bind.Archive))
		targets, err := run.moveBind(source, rel)
		if err != nil {
			return coded(err, "恢复 bind 失败："+bind.Source)
		}
		if err := run.applyBindOwnership(bind, targets); err != nil {
			return err
		}
		run.result.Binds = append(run.result.Binds, protocol.DockerBackupRestoreObject{
			Name: bind.Source, Action: "restored", Detail: rel,
		})
	}
	return nil
}

// applyBindOwnership sets the owner of a freshly moved bind tree. The default is
// the manifest's own pair; an override wins over it.
func (run *restoreRun) applyBindOwnership(bind protocol.DockerBackupBind,
	targets []string) error {
	choice := run.plan.ownership.bind(bind)
	uid, gid := choice.concrete(bind.UID, bind.GID)
	changed, skipped, err := chownTree(targets, uid, gid)
	if err != nil {
		return err
	}
	run.recordOwnership(protocol.DockerBackupRestoreOwnership{
		Kind: "bind", Name: bind.Source, Source: choice.source,
		UID: &uid, GID: &gid, Files: changed,
	})
	run.warnOwnership("bind "+bind.Source, skipped)
	return nil
}

// moveBind returns the paths the bind now occupies: the target itself, or every
// child for a bind of the project root.
func (run *restoreRun) moveBind(source, rel string) ([]string, error) {
	if rel == "." {
		return run.moveBindChildren(source)
	}
	target := filepath.Join(run.dir, filepath.FromSlash(rel))
	if !pathWithin(run.dir, target) {
		return nil, invalid("bind 目标越界")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return nil, err
	}
	if err := os.Rename(source, target); err != nil {
		return nil, err
	}
	return []string{target}, nil
}

// moveBindChildren handles a bind of the project root itself: the staged tree
// is merged into the (new, empty) project directory.
func (run *restoreRun) moveBindChildren(source string) ([]string, error) {
	entries, err := os.ReadDir(source)
	if err != nil {
		return nil, err
	}
	targets := make([]string, 0, len(entries))
	for _, entry := range entries {
		target := filepath.Join(run.dir, entry.Name())
		if !pathWithin(run.dir, target) {
			return nil, invalid("bind 目标越界")
		}
		if err := os.Rename(filepath.Join(source, entry.Name()), target); err != nil {
			return nil, err
		}
		targets = append(targets, target)
	}
	return targets, nil
}

// restoreImages loads every image tar from the bundle. It never pulls: the
// bytes are already local, and a missing tag after load is a failure, not a
// reason to reach a registry.
func (run *restoreRun) restoreImages(ctx context.Context) error {
	for _, image := range run.bundle.Manifest.Images {
		if err := run.restoreImage(ctx, image); err != nil {
			return err
		}
	}
	return nil
}

func (run *restoreRun) restoreImage(ctx context.Context,
	image protocol.DockerBackupImage) error {
	if existing, err := run.r.Docker.InspectImage(ctx, image.Ref); err == nil &&
		sameImageID(existing.ID, image.ID) {
		run.recordImage(image, "kept", "本机已有相同镜像 ID")
		return nil
	}
	archive := filepath.Join(run.bundle.ExtractDir, filepath.FromSlash(image.Archive))
	if _, err := run.r.Docker.LoadImage(ctx, archive); err != nil {
		return coded(err, "加载镜像失败："+image.Ref)
	}
	info, err := run.r.Docker.InspectImage(ctx, image.Ref)
	if err != nil {
		return coded(err, "镜像加载后无法按 tag 找到："+image.Ref)
	}
	if image.ID != "" && !sameImageID(info.ID, image.ID) {
		return invalid("镜像 " + image.Ref + " 的 ID 与清单不符")
	}
	if !platformMatches(imagePlatform(info), run.r.nowArch()) {
		return invalid("镜像 " + image.Ref + " 的实际架构与目标机不兼容")
	}
	run.recordImage(image, "loaded", "")
	run.ensureTags(ctx, image, info.ID)
	return nil
}

// ensureTags re-checks every recorded reference. A tar may carry only the
// primary tag; a missing alias is reported, not silently accepted.
func (run *restoreRun) ensureTags(ctx context.Context, image protocol.DockerBackupImage,
	id string) {
	for _, ref := range image.Refs {
		if ref == image.Ref {
			continue
		}
		info, err := run.r.Docker.InspectImage(ctx, ref)
		if err != nil || !sameImageID(info.ID, id) {
			run.result.Warnings = append(run.result.Warnings,
				"镜像别名 "+ref+" 未随归档恢复")
		}
	}
}

func (run *restoreRun) recordImage(image protocol.DockerBackupImage, action, detail string) {
	run.result.Images = append(run.result.Images, protocol.DockerBackupRestoreObject{
		Name: image.Ref, Action: action, Detail: detail,
	})
}

// restoreVolumes creates the missing local volumes and unpacks their data into
// the mountpoint the daemon reports.
func (run *restoreRun) restoreVolumes(ctx context.Context) error {
	for _, volume := range run.bundle.Manifest.Volumes {
		if err := run.restoreVolume(ctx, volume); err != nil {
			return err
		}
	}
	return nil
}

func (run *restoreRun) restoreVolume(ctx context.Context,
	volume protocol.DockerBackupVolume) error {
	existing, err := run.r.Docker.InspectVolume(ctx, volume.Name)
	if err == nil {
		if run.opt.VolumePolicy != protocol.DockerBackupVolumeSkip {
			return conflictError([]protocol.DockerBackupConflict{
				describeConflict("volume", volume.Name, "卷已存在"),
			})
		}
		run.result.Volumes = append(run.result.Volumes, protocol.DockerBackupRestoreObject{
			Name: volume.Name, Action: "skipped", Detail: existing.Driver,
		})
		return nil
	}
	if dockerctl.CodeOf(err) != protocol.CodeDockerContainerNotFound {
		return err
	}
	created, err := run.r.Docker.CreateVolume(ctx, volume.Name)
	if err != nil {
		return coded(err, "创建卷失败："+volume.Name)
	}
	run.createdVolumes = append(run.createdVolumes, volume.Name)
	mountpoint, err := run.volumeMountpoint(ctx, created, volume.Name)
	if err != nil {
		return err
	}
	if err := run.extractVolumeData(ctx, volume, mountpoint); err != nil {
		return err
	}
	run.result.Volumes = append(run.result.Volumes, protocol.DockerBackupRestoreObject{
		Name: volume.Name, Action: "created",
	})
	return nil
}

// extractVolumeData unpacks a volume into the mountpoint it was created with,
// and gives the data the ownership the archive recorded or the caller asked for.
// Only a volume this run created gets here: a skipped one is never touched.
func (run *restoreRun) extractVolumeData(ctx context.Context,
	volume protocol.DockerBackupVolume, mountpoint string) error {
	choice := run.plan.ownership.volume(volume.Name)
	archive := filepath.Join(run.bundle.ExtractDir, filepath.FromSlash(volume.Archive))
	stats, err := ExtractVolumeTarOwned(ctx, archive, mountpoint, run.r.Limits,
		entryOwner{apply: true, uid: choice.uid, gid: choice.gid})
	if err != nil {
		return coded(err, "恢复卷数据失败："+volume.Name)
	}
	rootChanged, err := run.applyVolumeRoot(volume, mountpoint, choice)
	if err != nil {
		return err
	}
	record := protocol.DockerBackupRestoreOwnership{Kind: "volume", Name: volume.Name,
		Source: choice.source, Files: stats.Owned + rootChanged}
	if choice.forced() {
		uid, gid := choice.concrete(0, 0)
		record.UID, record.GID = &uid, &gid
	}
	run.recordOwnership(record)
	run.warnOwnership("卷 "+volume.Name, stats.Skipped)
	return nil
}

// applyVolumeRoot gives the mountpoint itself the forced owner. Without an
// override the daemon's own root is kept: the bundle carries no volume root.
func (run *restoreRun) applyVolumeRoot(volume protocol.DockerBackupVolume,
	mountpoint string, choice ownershipChoice) (int, error) {
	if !choice.forced() {
		return 0, nil
	}
	uid, gid := choice.concrete(0, 0)
	changed, err := chownTo(mountpoint, uid, gid)
	if errors.Is(err, errOwnershipDenied) {
		run.warnOwnership("卷 "+volume.Name+" 的挂载点", 1)
		return 0, nil
	}
	if err != nil {
		return 0, coded(err, "设置卷挂载点属主失败")
	}
	if !changed {
		return 0, nil
	}
	return 1, nil
}

// volumeMountpoint trusts only Docker's own answer, and only a directory that
// is not a symlink.
func (run *restoreRun) volumeMountpoint(ctx context.Context,
	created protocol.DockerVolume, name string) (string, error) {
	volume := created
	if strings.TrimSpace(volume.Mountpoint) == "" {
		inspected, err := run.r.Docker.InspectVolume(ctx, name)
		if err != nil {
			return "", coded(err, "读取卷挂载点失败："+name)
		}
		volume = inspected
	}
	mountpoint := filepath.Clean(strings.TrimSpace(volume.Mountpoint))
	if mountpoint == "" || !filepath.IsAbs(mountpoint) {
		return "", invalid("卷 " + name + " 的挂载点无效")
	}
	info, err := os.Lstat(mountpoint)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", invalid("卷 " + name + " 的挂载点不是普通目录")
	}
	return mountpoint, nil
}

// writeComposeFiles writes the validated compose side files 0600, applying the
// planned port overrides to the copy. The bytes are hashed again on the way out:
// the staging file is local, but the digest check is cheap and proves the writer
// stored what the validator accepted. The archive is never touched.
func (run *restoreRun) writeComposeFiles() error {
	for _, file := range run.bundle.Manifest.Files {
		name, ok := composeSideName(file.Path)
		if !ok {
			return invalid("compose 文件名无效：" + file.Path)
		}
		source := filepath.Join(run.bundle.ExtractDir, filepath.FromSlash(file.Path))
		body, err := readComposeCopy(source, file.SHA256)
		if err != nil {
			return err
		}
		body, err = rewriteComposePorts(body, name, run.plan.rewrites)
		if err != nil {
			return err
		}
		if err := writeComposeCopy(filepath.Join(run.dir, name), body); err != nil {
			return err
		}
		run.result.Files = append(run.result.Files, name)
	}
	run.result.PortChanges = portChanges(run.plan.rewrites)
	return nil
}

// readComposeCopy reads one staged compose file and proves it still matches the
// manifest digest before anything is derived from it.
func readComposeCopy(source, want string) ([]byte, error) {
	body, err := os.ReadFile(source)
	if err != nil {
		return nil, coded(err, "读取 compose 暂存文件失败")
	}
	sum := sha256.Sum256(body)
	if hex.EncodeToString(sum[:]) != want {
		return nil, invalid("compose 文件在恢复前发生变化：" + filepath.Base(source))
	}
	return body, nil
}

// writeComposeCopy stores one side file 0600 through a sibling temp file, so a
// bind of the project root that already placed a file with the same name in the
// new project directory is replaced by the manifest's copy instead of failing.
func writeComposeCopy(target string, body []byte) error {
	message := "写入 " + filepath.Base(target) + " 失败"
	temp, err := os.CreateTemp(filepath.Dir(target), ".compose-*")
	if err != nil {
		return coded(err, message)
	}
	name := temp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = temp.Close()
			_ = os.Remove(name)
		}
	}()
	if _, err := temp.Write(body); err != nil {
		return coded(err, message)
	}
	if err := temp.Sync(); err != nil {
		return coded(err, message)
	}
	if err := temp.Close(); err != nil {
		return coded(err, message)
	}
	if err := os.Rename(name, target); err != nil {
		return coded(err, message)
	}
	ok = true
	return nil
}
