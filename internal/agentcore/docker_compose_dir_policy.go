package agentcore

// Compose project directories: host policy (P11 F1).
//
// A custom Compose project directory is chosen by the operator but written and
// deleted by the agent, which runs as root. Every rule below answers one
// question before the panel may adopt a directory: may this node own it?
//
// Deny (checked against the cleaned path, so a descendant inherits its root):
//
//   - protected system trees — /etc, /usr, /bin, /sbin, /lib* (lib, lib32,
//     lib64, libx32), /boot, /dev, /proc, /sys, /run, /var/run, /root,
//     /var/lib (which contains /var/lib/docker). These are the trees whose loss
//     is a host incident, not a project removal, and the agent never writes
//     panel files into them either;
//   - any path with a docker.sock component: the daemon socket must never be
//     reachable as a project directory or as the directory of an override file;
//   - the panel's own tree in both directions — a project may not live inside
//     <root> (which covers every slot: docker/, www/, data/, state/, ...) and
//     may not be an ancestor of it (e.g. /opt or /);
//   - another Compose project's directory, equal to it, inside it or containing
//     it: relative binds resolve against the project directory, so overlapping
//     roots would let one project write into another's tree;
//   - a symbolic link, either at the directory itself or anywhere in its
//     existing ancestors. A resolved path that differs from the written one lets
//     a later delete reach a tree the operator never named.
//
// Allow — everything else, under two extra rules:
//
//  1. adopting an existing directory requires it to be *empty*. A directory
//     that already holds files is refused instead of adopted: compose.yaml could
//     belong to someone else, and any other entry would be user data the panel
//     has no business writing next to or deleting. A project that already owns
//     its directory (the persisted mapping) may be re-saved after the operator
//     added files — that is the user's directory, and Remove preserves those
//     files (see removeComposeProjectDir);
//  2. a missing directory may be created only below an existing, ordinary,
//     symlink-free ancestor, and never as a new top-level entry in "/".
//
// Removal is the other half of the policy and lives here too: the panel deletes
// only the files it wrote (compose.yaml, .env, the known override names and its
// own .compose-*.yaml temp files) and then rmdir. A directory that still holds
// anything else is preserved and reported. os.RemoveAll is never used for a
// project directory, default or custom, so "delete the project" can never
// become "delete a host tree".

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// protectedSystemRoots are the host trees no project directory may be or live
// under. /var/lib/docker comes before /var/lib so the more specific name is what
// the operator is shown. The lib variants are separate entries because filepath
// containment cannot turn "lib" into "lib64".
var protectedSystemRoots = []string{
	"/etc",
	"/usr",
	"/bin",
	"/sbin",
	"/lib",
	"/lib32",
	"/lib64",
	"/libx32",
	"/boot",
	"/dev",
	"/proc",
	"/sys",
	"/run",
	"/var/run",
	"/root",
	"/var/lib/docker",
	"/var/lib",
}

// refuseCustomDir is the one error shape of this policy: 422 compose-invalid,
// so the panel can show the message as a field error instead of a 500.
func refuseCustomDir(msg string) error {
	return dockerctl.Coded(protocol.CodeDockerComposeInvalid, msg)
}

// checkSystemRoot refuses a protected system tree, its descendants and any path
// that names the Docker socket.
func checkSystemRoot(clean string) error {
	for _, root := range protectedSystemRoots {
		if pathWithin(root, clean) {
			return refuseCustomDir("自定义项目目录不能位于系统目录 " + root + " 内")
		}
	}
	for _, part := range strings.Split(filepath.ToSlash(clean), "/") {
		if part == "docker.sock" {
			return refuseCustomDir("自定义项目目录不能是 docker.sock")
		}
	}
	return nil
}

// checkAdoptableDir is the filesystem half of the policy for a directory the
// panel does not own yet: it must be absent (and creatable safely) or an empty
// ordinary directory.
func checkAdoptableDir(clean string) error {
	info, err := os.Lstat(clean)
	if errors.Is(err, fs.ErrNotExist) {
		return checkCreatableDir(clean)
	}
	if err != nil {
		return refuseCustomDir("自定义项目目录无法访问：" + err.Error())
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return refuseCustomDir("自定义项目目录不能是符号链接")
	}
	if !info.IsDir() {
		return refuseCustomDir("自定义项目目录已存在且不是目录")
	}
	entries, err := os.ReadDir(clean)
	if err != nil {
		return refuseCustomDir("自定义项目目录无法读取：" + err.Error())
	}
	if len(entries) != 0 {
		return refuseCustomDir("自定义项目目录必须是空目录（不能包含已有文件或子目录），请先清空或换一个新目录")
	}
	return nil
}

// checkCreatableDir finds the nearest existing ancestor of a directory the
// panel is about to create. It must be an ordinary directory (not a symlink, not
// a file) and must not be "/": the agent creates project directories, never new
// top-level entries in the host root. The ancestor's symlink resolution is
// verified separately by checkSymlinkEscape.
func checkCreatableDir(clean string) error {
	ancestor := filepath.Dir(clean)
	for {
		info, err := os.Lstat(ancestor)
		switch {
		case err == nil:
			if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				return refuseCustomDir("自定义项目目录的上级目录不是普通目录：" + ancestor)
			}
			if ancestor == string(os.PathSeparator) {
				return refuseCustomDir("自定义项目目录不能在 / 下新建")
			}
			return nil
		case errors.Is(err, fs.ErrNotExist):
			parent := filepath.Dir(ancestor)
			if parent == ancestor {
				return refuseCustomDir("自定义项目目录没有可用的上级目录")
			}
			ancestor = parent
		default:
			return refuseCustomDir("自定义项目目录的上级目录无法访问：" + err.Error())
		}
	}
}

// checkSymlinkEscape compares the path with the resolved path of the directory
// and of its nearest existing ancestor. A symlinked project directory — or a
// symlinked parent such as /tmp/x -> /var/run — would let a later delete reach
// a tree other than the one the operator named.
func checkSymlinkEscape(clean string) error {
	if info, err := os.Lstat(clean); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return refuseCustomDir("自定义项目目录不能是符号链接")
		}
		if resolved, err := filepath.EvalSymlinks(clean); err == nil && resolved != clean {
			return refuseCustomDir("自定义项目目录解析符号链接后发生变化")
		}
	}
	ancestor := filepath.Dir(clean)
	for {
		_, err := os.Lstat(ancestor)
		if err == nil {
			resolved, err := filepath.EvalSymlinks(ancestor)
			if err != nil {
				return refuseCustomDir("自定义项目目录的上级目录无法解析")
			}
			if resolved != ancestor {
				return refuseCustomDir("自定义项目目录的上级目录解析符号链接后发生变化")
			}
			return nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return refuseCustomDir("自定义项目目录的上级目录无法访问：" + err.Error())
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			return nil
		}
		ancestor = parent
	}
}

// validateStoredCustomDir re-applies the static host rules to a directory the
// database already maps to a project, before a re-save writes into it. The
// emptiness rule is deliberately absent: the project owns the directory, and
// files the operator added next to it must not make the project unsavable.
func (m *composeManager) validateStoredCustomDir(dir string) error {
	if dir == "" || dir == string(os.PathSeparator) || !filepath.IsAbs(dir) || hasDotDotSegment(dir) {
		return refuseCustomDir("自定义项目目录无效")
	}
	if err := checkSystemRoot(dir); err != nil {
		return err
	}
	if err := m.checkPanelTrees(dir); err != nil {
		return err
	}
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		if err := checkCreatableDir(dir); err != nil {
			return err
		}
	}
	return checkSymlinkEscape(dir)
}

// assertRemovableCustomDir re-checks a persisted custom directory before Remove
// touches it. The mapping was validated when it was saved, but a tampered or
// corrupted row must not turn a removal into a write into /etc or through a
// symlink the operator created afterwards.
func assertRemovableCustomDir(dir string) error {
	if dir == "" || dir == string(os.PathSeparator) || !filepath.IsAbs(dir) {
		return refuseCustomDir("项目目录无效，拒绝删除")
	}
	if err := checkSystemRoot(filepath.Clean(dir)); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return refuseCustomDir("项目目录无法访问，拒绝删除：" + err.Error())
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return refuseCustomDir("项目目录是符号链接，拒绝删除")
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil && resolved != dir {
		return refuseCustomDir("项目目录解析符号链接后发生变化，拒绝删除")
	}
	return nil
}

// composeDirFile reports whether name is a file the panel itself writes into a
// project directory. composeBackupFiles is the same closed list the backup
// copies: what the panel backs up is exactly what it may delete, plus the .env
// rotation copy and the .compose-* temporaries of the atomic writers.
func composeDirFile(name string) bool {
	for _, base := range composeBackupFiles {
		if name == base {
			return true
		}
	}
	if name == composeEnvBackup {
		return true
	}
	return strings.HasPrefix(name, ".compose-")
}

// removeComposeProjectDir deletes the panel's own files and then the directory
// itself, and returns the number of entries it left in place. It never recurses
// into a subdirectory, never follows a symlink and never calls RemoveAll: a
// project directory may hold files the operator put there, and those belong to
// the operator. A non-empty result is reported to the caller instead of being
// forced away.
func removeComposeProjectDir(dir string) (int, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, dockerctl.Coded(protocol.CodeDockerError, "读取项目目录失败："+err.Error())
	}
	kept := 0
	for _, entry := range entries {
		if entry.IsDir() || !composeDirFile(entry.Name()) {
			kept++
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil &&
			!errors.Is(err, fs.ErrNotExist) {
			return 0, dockerctl.Coded(protocol.CodeDockerError, "删除面板文件失败："+err.Error())
		}
	}
	if kept > 0 {
		return kept, nil
	}
	if err := os.Remove(dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		// A concurrent writer may have added a file between ReadDir and
		// Remove. Report what is left instead of deleting it.
		if remaining, readErr := os.ReadDir(dir); readErr == nil && len(remaining) > 0 {
			return len(remaining), nil
		}
		return 0, dockerctl.Coded(protocol.CodeDockerError, "删除项目目录失败："+err.Error())
	}
	return 0, nil
}

// composeDirPreservedNote is the message Remove appends when it had to leave a
// directory in place. It names the directory and the count so the operator can
// decide whether the extra files are theirs.
func composeDirPreservedNote(dir string, entries int) string {
	return fmt.Sprintf("项目目录 %s 仍有 %d 项非面板文件，目录已保留，请确认后手工删除", dir, entries)
}
