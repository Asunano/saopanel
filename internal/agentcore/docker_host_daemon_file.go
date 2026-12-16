package agentcore

// The daemon.json file half of the mirror write: read, back up, write and
// restore. It is split from docker_host_mirror.go so both files stay inside
// the architecture budget.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

func readDaemonFile(path string) ([]byte, bool, error) {
	raw, err := os.ReadFile(filepath.Clean(path))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, dockerctl.Coded(protocol.CodeDockerError, "无法读取 daemon.json："+err.Error())
	}
	return raw, true, nil
}

// backupDaemon keeps one backup, the file as it was before this write. A
// missing original removes a stale backup so a later rollback cannot resurrect
// a configuration the operator already deleted. The copy carries the
// original's permission bits: daemon.json may be restricted on purpose.
func (d *dockerInstaller) backupDaemon(base []byte, existed bool) (string, error) {
	path := d.daemonPath + dockerDaemonBackupSuf
	if !existed {
		_ = os.Remove(path)
		return "", nil
	}
	if err := writeDaemonFile(path, base); err != nil {
		return "", err
	}
	if mode, ok := fileMode(d.daemonPath); ok {
		if err := os.Chmod(path, mode); err != nil {
			return "", dockerctl.Coded(protocol.CodeDockerError, "无法设置 daemon.json 备份权限："+err.Error())
		}
	}
	return path, nil
}

// writeDaemonFile replaces path atomically. An existing file keeps its
// permission bits: a fresh inode with the default mode would widen a daemon.json
// the operator restricted.
func writeDaemonFile(path string, data []byte) error {
	clean := filepath.Clean(path)
	if err := os.MkdirAll(filepath.Dir(clean), 0o755); err != nil {
		return dockerctl.Coded(protocol.CodeDockerError, "无法创建 daemon.json 目录："+err.Error())
	}
	mode, existed := fileMode(clean)
	if !existed {
		mode = 0o644
	}
	tmp := clean + ".saopanel.tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return dockerctl.Coded(protocol.CodeDockerError, "无法写入 daemon.json："+err.Error())
	}
	if existed {
		// WriteFile applies the umask to a file it creates, so a mode wider
		// than the umask needs the explicit chmod.
		if err := os.Chmod(tmp, mode); err != nil {
			_ = os.Remove(tmp)
			return dockerctl.Coded(protocol.CodeDockerError, "无法设置 daemon.json 权限："+err.Error())
		}
	}
	if err := os.Rename(tmp, clean); err != nil {
		_ = os.Remove(tmp)
		return dockerctl.Coded(protocol.CodeDockerError, "无法替换 daemon.json："+err.Error())
	}
	return nil
}

// fileMode is the permission bits of an existing file; ok is false when it
// does not exist.
func fileMode(path string) (fs.FileMode, bool) {
	info, err := os.Stat(filepath.Clean(path))
	if err != nil {
		return 0, false
	}
	return info.Mode().Perm(), true
}

func restoreDaemonFile(path string, base []byte, existed bool) error {
	if existed {
		return writeDaemonFile(path, base)
	}
	err := os.Remove(filepath.Clean(path))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("无法删除 daemon.json：%w", err)
	}
	return nil
}
