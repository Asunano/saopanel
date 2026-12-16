package dockerbackup

// The generated project tree: compose.yaml plus a binds/<n> copy of every
// absolute bind. The existing exporter then treats the generated project like
// any panel project, so the bundle layout, bind digest and restore behavior are
// shared. The tree is temporary; only the archive survives.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"saopanel/internal/dockerctl"
)

var (
	errBindMissing = errors.New("bind 源不存在")
	errBindSpecial = errors.New("bind 源不是普通文件或目录")
)

// prepareContainerProject writes compose.yaml and copies every absolute bind
// under binds/<n>. The compose body is returned for parsing and manifest hashing.
func prepareContainerProject(ctx context.Context, dir string, spec dockerctl.ContainerBackupSpec,
	warnings, unsupported *[]string) ([]byte, error) {
	if err := os.MkdirAll(filepath.Join(dir, "binds"), 0o700); err != nil {
		return nil, coded(err, "创建临时项目目录失败")
	}
	mounts, err := prepareContainerMounts(ctx, dir, spec, warnings, unsupported)
	if err != nil {
		return nil, err
	}
	*unsupported = append(*unsupported, containerUnsupportedFields(spec)...)
	if filtered := len(spec.Config.Labels) - len(containerLabels(spec.Config.Labels)); filtered > 0 {
		*warnings = append(*warnings,
			fmt.Sprintf("已过滤 %d 个 Docker Compose 内部标签", filtered))
	}
	body, err := yaml.Marshal(buildContainerComposeDoc(spec, mounts, unsupported))
	if err != nil {
		return nil, coded(err, "生成 compose.yaml 失败")
	}
	if err := writeContainerComposeFile(filepath.Join(dir, composeMainFile), body); err != nil {
		return nil, err
	}
	return body, nil
}

func writeContainerComposeFile(path string, body []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return coded(err, "写入临时 compose.yaml 失败")
	}
	if _, err := file.Write(body); err != nil {
		_ = file.Close()
		return coded(err, "写入临时 compose.yaml 失败")
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return coded(err, "写入临时 compose.yaml 失败")
	}
	return file.Close()
}

func prepareContainerMounts(ctx context.Context, dir string,
	spec dockerctl.ContainerBackupSpec, warnings, unsupported *[]string) (
	[]containerMountEntry, error) {
	mounts := append([]dockerctl.ContainerBackupMount{}, spec.Mounts...)
	sort.Slice(mounts, func(i, j int) bool {
		if mounts[i].Destination != mounts[j].Destination {
			return mounts[i].Destination < mounts[j].Destination
		}
		return mounts[i].Type < mounts[j].Type
	})
	out := make([]containerMountEntry, 0, len(mounts))
	bindIndex := 0
	for _, mount := range mounts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		destination := strings.TrimSpace(mount.Destination)
		if destination == "" {
			*unsupported = append(*unsupported, "存在缺少容器目标路径的挂载，未重建")
			continue
		}
		if extra := unsupportedMountMode(mount.Mode); extra != "" {
			*unsupported = append(*unsupported,
				"挂载选项 "+extra+" 未重建："+destination)
		}
		if propagation := strings.TrimSpace(mount.Propagation); propagation != "" &&
			propagation != "rprivate" {
			*unsupported = append(*unsupported,
				"bind 传播属性 "+propagation+" 未重建："+destination)
		}
		if mount.Type == "bind" {
			entry, ok, err := prepareBindMount(ctx, dir, mount, bindIndex,
				destination, warnings, unsupported)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			bindIndex++
			out = append(out, containerMountEntry{Service: entry})
			continue
		}
		if mount.Type == "volume" {
			entry, ok := prepareVolumeMount(mount, destination, unsupported)
			if ok {
				out = append(out, containerMountEntry{Service: entry, VolumeName: strings.TrimSpace(mount.Name)})
			}
			continue
		}
		if mount.Type != "tmpfs" {
			*unsupported = append(*unsupported,
				"挂载类型 "+mount.Type+" 不受支持，未重建："+destination)
		}
	}
	return out, nil
}

// unsupportedMountMode reports a mount option the generated compose does not
// carry. Only rw/ro are expressed (as the absence or presence of ":ro");
// SELinux labels, propagation and bind options are named instead of guessed.
func unsupportedMountMode(mode string) string {
	mode = strings.TrimSpace(mode)
	switch mode {
	case "", "rw", "ro":
		return ""
	default:
		return mode
	}
}

func prepareVolumeMount(mount dockerctl.ContainerBackupMount, destination string,
	unsupported *[]string) (string, bool) {
	name := strings.TrimSpace(mount.Name)
	if _, err := dockerctl.NormalizeStorageName(name, "存储卷名"); err != nil {
		*unsupported = append(*unsupported, "卷名 "+name+" 无效，未导出")
		return "", false
	}
	entry := name + ":" + destination
	if !mount.RW {
		entry += ":ro"
	}
	return entry, true
}

func prepareBindMount(ctx context.Context, dir string, mount dockerctl.ContainerBackupMount,
	index int, destination string, warnings, unsupported *[]string) (string, bool, error) {
	source := strings.TrimSpace(mount.Source)
	if source == "" || !filepath.IsAbs(source) {
		*unsupported = append(*unsupported, "bind 缺少绝对源路径，未导出："+destination)
		return "", false, nil
	}
	// The filter runs on the resolved path, so a symlink cannot smuggle a
	// critical source past the name check. A path that does not resolve is
	// left to copyBindSource, which reports it as missing.
	if resolved, err := filepath.EvalSymlinks(source); err == nil && unsafeBindSource(resolved) {
		*unsupported = append(*unsupported, "bind "+source+" 是宿主关键路径，未导出")
		return "", false, nil
	}
	relative := "binds/" + strconv.Itoa(index)
	target := filepath.Join(dir, filepath.FromSlash(relative))
	if err := copyBindSource(ctx, source, target, warnings); err != nil {
		switch {
		case errors.Is(err, errBindMissing):
			*unsupported = append(*unsupported, "bind "+source+" 不存在，未导出")
		case errors.Is(err, errBindSpecial):
			*unsupported = append(*unsupported,
				"bind "+source+" 不是普通文件或目录，未导出")
		default:
			return "", false, coded(err, "复制 bind 数据失败")
		}
		return "", false, nil
	}
	entry := "./" + relative + ":" + destination
	if !mount.RW {
		entry += ":ro"
	}
	return entry, true, nil
}

func unsafeBindSource(source string) bool {
	clean := filepath.Clean(source)
	if filepath.Base(clean) == "docker.sock" {
		return true
	}
	for _, root := range []string{"/proc", "/sys", "/dev"} {
		if pathWithin(root, clean) {
			return true
		}
	}
	return false
}

func copyBindSource(ctx context.Context, source, target string, warnings *[]string) error {
	resolved, err := filepath.EvalSymlinks(source)
	if err != nil {
		if os.IsNotExist(err) {
			return errBindMissing
		}
		return err
	}
	if resolved != filepath.Clean(source) {
		*warnings = append(*warnings, "bind "+source+" 是符号链接，已复制其目标")
	}
	info, err := os.Stat(resolved)
	if err != nil {
		if os.IsNotExist(err) {
			return errBindMissing
		}
		return err
	}
	if info.IsDir() {
		return copyBindDir(ctx, resolved, target, info, warnings)
	}
	if info.Mode().IsRegular() {
		return copyBindFile(resolved, target, info)
	}
	return errBindSpecial
}

func copyBindDir(ctx context.Context, source, target string, root fs.FileInfo,
	warnings *[]string) error {
	if err := os.MkdirAll(target, 0o700); err != nil {
		return err
	}
	dirs := []bindDirMode{{path: target, info: root}}
	count := 0
	err := filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if path == source {
			return nil
		}
		count++
		if count > maxBundleEntries {
			return fmt.Errorf("bind 条目超过 %d 个", maxBundleEntries)
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		dest := filepath.Join(target, rel)
		info, err := entry.Info()
		if err != nil {
			return err
		}
		switch {
		case entry.Type()&os.ModeSymlink != 0:
			*warnings = append(*warnings, "bind 中的符号链接 "+rel+" 未复制")
			return nil
		case entry.IsDir():
			if err := os.MkdirAll(dest, 0o700); err != nil {
				return err
			}
			dirs = append(dirs, bindDirMode{path: dest, info: info})
			return nil
		case info.Mode().IsRegular():
			return copyBindFile(path, dest, info)
		default:
			*warnings = append(*warnings, "bind 中的特殊文件 "+rel+" 未复制")
			return nil
		}
	})
	if err != nil {
		return err
	}
	return applyBindDirModes(dirs)
}

// bindDirMode is one directory whose source mode is applied after its children
// exist: applying a read-only mode before writing would fail for a non-root
// agent.
type bindDirMode struct {
	path string
	info fs.FileInfo
}

func applyBindDirModes(dirs []bindDirMode) error {
	for i := len(dirs) - 1; i >= 0; i-- {
		if err := applyBindMode(dirs[i].path, dirs[i].info); err != nil {
			return err
		}
	}
	return nil
}

func copyBindFile(source, target string, info fs.FileInfo) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = out.Close()
			_ = os.Remove(target)
		}
	}()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	ok = true
	return applyBindMode(target, info)
}

// applyBindMode keeps the source mode and makes a best-effort ownership copy:
// a non-root agent cannot chown, but the mode and bytes still restore.
func applyBindMode(target string, info fs.FileInfo) error {
	if err := os.Chmod(target, info.Mode().Perm()); err != nil {
		return err
	}
	uid, gid := fileUIDGID(info)
	_ = os.Chown(target, uid, gid)
	return nil
}
