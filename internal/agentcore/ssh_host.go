package agentcore

//lint:allow-exec sshd -t/-T, systemctl reload and ssh-keygen -l with a fixed
//lint:allow-exec argv. This is the agent's single privileged SSH execution
//lint:allow-exec layer; sshdharden only parses and renders.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"saopanel/internal/sshdharden"
)

type agentSSHHost struct {
	backupRoot string
	keygen     string
	now        func() time.Time
}

func (h *agentSSHHost) Snapshot(paths ...string) ([]sshdharden.Snapshot, string, error) {
	if err := os.MkdirAll(h.backupRoot, 0o700); err != nil {
		return nil, "", err
	}
	dir, err := os.MkdirTemp(h.backupRoot, "ssh-"+h.clock().Format("20060102T150405")+"-")
	if err != nil {
		return nil, "", err
	}
	var out []sshdharden.Snapshot
	for i, path := range paths {
		snap, err := h.snapshotOne(path, dir, i)
		if err != nil {
			_ = os.RemoveAll(dir)
			return nil, "", err
		}
		out = append(out, snap)
	}
	return out, dir, nil
}

func (h *agentSSHHost) snapshotOne(path, dir string, index int) (sshdharden.Snapshot, error) {
	snap := sshdharden.Snapshot{Path: path}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return snap, nil
	}
	if err != nil {
		return snap, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return snap, fmt.Errorf("%s 不是普通文件", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return snap, err
	}
	snap.Existed = true
	snap.Mode = info.Mode().Perm()
	snap.Data = data
	snap.Backup = filepath.Join(dir, fmt.Sprintf("%03d-%s", index, filepath.Base(path)))
	if err := os.WriteFile(snap.Backup, data, 0o600); err != nil {
		return snap, err
	}
	return snap, nil
}

func (h *agentSSHHost) Restore(snaps []sshdharden.Snapshot) error {
	for _, snap := range snaps {
		if snap.Existed {
			if err := writeAtomic(snap.Path, snap.Data, snap.Mode); err != nil {
				return err
			}
			continue
		}
		if err := os.Remove(snap.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (h *agentSSHHost) WriteFile(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeAtomic(path, data, mode)
}

func (h *agentSSHHost) Remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (h *agentSSHHost) SshdTest(ctx context.Context, sshd, main string) (string, error) {
	return runFixed(ctx, sshd, "-t", "-f", main)
}

func (h *agentSSHHost) SshdEffective(ctx context.Context, sshd, main string) (string, error) {
	return runFixed(ctx, sshd, "-T", "-f", main)
}

func (h *agentSSHHost) Reload(ctx context.Context, systemctl, unit string) error {
	out, err := runFixed(ctx, systemctl, "reload", unit)
	if err != nil {
		if text := strings.TrimSpace(out); text != "" {
			return fmt.Errorf("%w: %s", err, text)
		}
		return err
	}
	return nil
}

func (h *agentSSHHost) PublicKeyCount(path string) (int, error) {
	keygen := h.keygen
	if keygen == "" {
		keygen = "ssh-keygen"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := runFixed(ctx, keygen, "-l", "-f", path)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) != "" {
			n++
		}
	}
	return n, nil
}

func (h *agentSSHHost) clock() time.Time {
	if h.now == nil {
		return time.Now()
	}
	return h.now()
}

func runFixed(ctx context.Context, bin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}
