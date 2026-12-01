package agentcore

//lint:allow-exec ufw status/allow/deny/delete and systemctl is-active with a
//lint:allow-exec fixed argv built by internal/firewall. No request field can
//lint:allow-exec supply a program, an argv token, a shell or a path.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"saopanel/internal/firewall"
)

type agentFirewallHost struct {
	pendingDir string
}

func newAgentFirewallHost(stateDir string) *agentFirewallHost {
	return &agentFirewallHost{pendingDir: filepath.Join(stateDir, "pending")}
}

func (h *agentFirewallHost) LookPath(name string) (string, error) {
	if name != "ufw" && name != "systemctl" {
		return "", fmt.Errorf("firewall: binary %q is not allowed", name)
	}
	return exec.LookPath(name)
}

func (h *agentFirewallHost) Run(ctx context.Context, argv []string) (firewall.ExecResult, error) {
	var out firewall.ExecResult
	if len(argv) == 0 {
		return out, errors.New("firewall: empty argv")
	}
	switch filepath.Base(argv[0]) {
	case "ufw", "systemctl":
	default:
		return out, fmt.Errorf("firewall: binary %q is not allowed", argv[0])
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	out.Stdout, out.Stderr = stdout.String(), stderr.String()
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if err == nil {
		return out, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		out.ExitCode = exit.ExitCode()
		return out, nil
	}
	return out, err
}

func (h *agentFirewallHost) Dial(ctx context.Context, network, address string) (net.Conn, error) {
	if network != "tcp4" && network != "tcp6" {
		return nil, fmt.Errorf("firewall: network %q is not allowed", network)
	}
	dialer := net.Dialer{Timeout: 2 * time.Second}
	return dialer.DialContext(ctx, network, address)
}

func (h *agentFirewallHost) LoadPending() ([]firewall.PendingFile, error) {
	exists, err := h.checkPendingDir()
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, nil
	}
	entries, err := os.ReadDir(h.pendingDir)
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	out := make([]firewall.PendingFile, 0, len(entries))
	for _, entry := range entries {
		file, ok, err := pendingEntry(h.pendingDir, entry)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		out = append(out, file)
	}
	return out, nil
}

func (h *agentFirewallHost) checkPendingDir() (bool, error) {
	info, err := os.Lstat(h.pendingDir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return false, errors.New("firewall: pending directory is a symlink")
	}
	if !info.IsDir() {
		return false, errors.New("firewall: pending path is not a directory")
	}
	if info.Mode().Perm()&0o077 != 0 {
		return false, fmt.Errorf("firewall: pending directory mode %04o, want 0700",
			info.Mode().Perm())
	}
	return true, nil
}

func pendingEntry(dir string, entry os.DirEntry) (firewall.PendingFile, bool, error) {
	if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
		return firewall.PendingFile{}, false, nil
	}
	if entry.Type()&os.ModeSymlink != 0 {
		return firewall.PendingFile{}, false,
			fmt.Errorf("firewall: pending file %s is a symlink", entry.Name())
	}
	info, err := entry.Info()
	if err != nil {
		return firewall.PendingFile{}, false, err
	}
	if !info.Mode().IsRegular() {
		return firewall.PendingFile{}, false,
			fmt.Errorf("firewall: pending file %s is not regular", entry.Name())
	}
	if info.Mode().Perm()&0o077 != 0 {
		return firewall.PendingFile{}, false,
			fmt.Errorf("firewall: pending file %s mode %04o, want 0600",
				entry.Name(), info.Mode().Perm())
	}
	if info.Size() > 1<<20 {
		return firewall.PendingFile{}, false,
			fmt.Errorf("firewall: pending file %s is too large", entry.Name())
	}
	raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
	if err != nil {
		return firewall.PendingFile{}, false, err
	}
	return firewall.PendingFile{Name: entry.Name(), Data: raw}, true, nil
}

func (h *agentFirewallHost) WritePending(name string, data []byte) error {
	if !firewall.ValidID(name) {
		return errors.New("firewall: invalid pending file name")
	}
	if err := os.MkdirAll(h.pendingDir, 0o700); err != nil {
		return err
	}
	if _, err := h.checkPendingDir(); err != nil {
		return err
	}
	target := filepath.Join(h.pendingDir, name+".json")
	tmp, err := os.CreateTemp(h.pendingDir, ".firewall-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		return err
	}
	if err := os.Chmod(target, 0o600); err != nil {
		return err
	}
	dir, err := os.Open(h.pendingDir)
	if err != nil {
		return err
	}
	if err := dir.Sync(); err != nil {
		_ = dir.Close()
		return err
	}
	return dir.Close()
}
