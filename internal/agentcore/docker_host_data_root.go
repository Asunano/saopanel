package agentcore

// The data directory a keep_data=false uninstall removes. It ends in a root
// `rm -rf`, so the rules are deliberately strict: a data-root that cannot be
// read, understood or recognised as a Docker data root removes nothing and
// says why, instead of falling back to a guess.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const dockerDataRootKey = "data-root"

// dockerDataDirMarkers are entries only a Docker data root carries. The
// directory must hold at least one of them before it is removed.
var dockerDataDirMarkers = map[string]bool{
	"image": true, "overlay2": true, "overlay": true, "aufs": true, "btrfs": true,
	"devicemapper": true, "vfs": true, "zfs": true, "fuse-overlayfs": true,
	"volumes": true, "containers": true, "network": true, "buildkit": true,
	"trust": true, "swarm": true, "plugins": true, "rootfs": true, "runtimes": true,
	"engine-id": true, "config.v2.json": true,
}

// dockerSystemDirs are never a data root, whatever daemon.json says.
var dockerSystemDirs = map[string]bool{
	"/": true, "/etc": true, "/usr": true, "/var": true, "/var/lib": true,
	"/home": true, "/root": true, "/boot": true, "/opt": true, "/srv": true,
	"/tmp": true, "/run": true, "/proc": true, "/sys": true, "/dev": true,
	"/bin": true, "/sbin": true, "/lib": true, "/lib64": true,
}

// removeDataDir removes the data root and records whether it did. It returns
// an error, and deletes nothing, whenever the target cannot be established.
func (d *dockerInstaller) removeDataDir(ctx context.Context, progress *uninstallProgress) (string, error) {
	target, custom, err := d.dataRootTarget()
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) && !custom {
		// The default root is only missing when the daemon never ran: there is
		// nothing to remove, which is not a failure.
		return "数据目录 " + target + " 不存在，无需删除", nil
	}
	if err != nil {
		return "", fmt.Errorf("无法检查数据目录 %s：%v；未删除任何目录", target, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("数据目录 %s 不是普通目录（符号链接或文件），未删除任何目录", target)
	}
	if !hasDockerMarker(target) {
		return "", fmt.Errorf("数据目录 %s 没有 Docker 数据根的标志条目，未删除任何目录", target)
	}
	if _, stderr, err := d.runner.Run(ctx, nil, "rm", "-rf", target); err != nil {
		return "", fmt.Errorf("删除 %s 失败：%v（%s）", target, err, dockerStepOutput(nil, stderr))
	}
	progress.dataRemoved = true
	return "已删除 " + target, nil
}

// dataRootTarget resolves the directory a keep_data=false uninstall removes:
// daemon.json's data-root when it names one, the default otherwise. custom is
// true when the file names it.
func (d *dockerInstaller) dataRootTarget() (target string, custom bool, err error) {
	target = d.dataDir
	if target == "" {
		target = dockerDataDir
	}
	base, existed, err := d.readDaemonFile()
	if err != nil {
		return "", false, fmt.Errorf("无法读取 %s，未删除任何目录：%v", d.daemonPath, err)
	}
	if !existed || strings.TrimSpace(string(base)) == "" {
		return target, false, nil
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(base, &doc); err != nil || doc == nil {
		return "", false, fmt.Errorf("%s 不是 JSON 对象，无法确认 data-root，未删除任何目录", d.daemonPath)
	}
	raw, ok := doc[dockerDataRootKey]
	if !ok {
		return target, false, nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil || strings.TrimSpace(value) == "" {
		return "", false, errors.New("daemon.json 的 data-root 不是非空字符串，未删除任何目录")
	}
	if err := validateDataRoot(value); err != nil {
		return "", false, err
	}
	return filepath.Clean(value), true, nil
}

// validateDataRoot accepts an absolute path of at least two components that is
// not a system directory and does not walk upwards.
func validateDataRoot(value string) error {
	if strings.ContainsAny(value, "\x00\r\n") || !filepath.IsAbs(value) {
		return fmt.Errorf("data-root %q 不是绝对路径，未删除任何目录", value)
	}
	for _, part := range strings.Split(value, "/") {
		if part == ".." {
			return fmt.Errorf("data-root %q 含上级目录段，未删除任何目录", value)
		}
	}
	if clean := filepath.Clean(value); pathDepth(clean) < 2 || dockerSystemDirs[clean] {
		return fmt.Errorf("data-root %q 不是合法的数据根目录（至少两级目录，且不能是系统目录），未删除任何目录", value)
	}
	return nil
}

// pathDepth counts the components of a cleaned absolute path: / is 0, /data
// is 1, /data/docker is 2.
func pathDepth(clean string) int {
	trimmed := strings.Trim(clean, "/")
	if trimmed == "" {
		return 0
	}
	return strings.Count(trimmed, "/") + 1
}

// hasDockerMarker reports whether dir holds one of the data root's own entries.
func hasDockerMarker(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if dockerDataDirMarkers[entry.Name()] {
			return true
		}
	}
	return false
}
