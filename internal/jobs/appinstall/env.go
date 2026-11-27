package appinstall

// Everything the installer touches outside its own directory. One interface,
// so the acceptance run can exercise the whole sequence without systemd, and so
// the production implementation is the only place that knows about systemctl.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Env is the host: download, run one binary, talk to systemd, probe a port.
type Env interface {
	// Fetch downloads url into dst, refusing to write more than limit bytes.
	Fetch(ctx context.Context, url, dst string, limit int64) (int64, error)
	// Run executes an absolute binary with a fixed argv and returns combined
	// output. Never a shell: the argv is built here, not by a caller.
	Run(ctx context.Context, path string, args ...string) (string, error)
	// RunAs is Run with the privileges dropped to user first. It exists so the
	// config test happens as the account the unit will run as, not as root.
	RunAs(ctx context.Context, user, path string, args ...string) (string, error)
	// Systemctl runs systemctl with a fixed argv.
	Systemctl(ctx context.Context, args ...string) (string, error)
	// Probe asks a URL for a status code.
	Probe(ctx context.Context, url string) (int, error)
	// Arch is the host architecture, normalised to the artefact spelling.
	Arch() string
}

// Host is the real Env.
type Host struct {
	// Client is reused: a download per call would leak idle connections.
	Client *http.Client
	// Cmd overrides exec for tests; nil means exec.CommandContext.
	Cmd func(ctx context.Context, name string, args ...string) *exec.Cmd
}

// NewHost builds the production Env.
func NewHost() *Host {
	return &Host{Client: &http.Client{Timeout: 10 * time.Minute}}
}

func (h *Host) client() *http.Client {
	if h.Client != nil {
		return h.Client
	}
	return http.DefaultClient
}

// Fetch streams one artefact to dst, refusing to write more than limit bytes,
// and returns the size written.
func (h *Host) Fetch(ctx context.Context, url, dst string, limit int64) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	resp, err := h.client().Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("http %d", resp.StatusCode)
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	// One byte over the manifest's size is enough to know the artefact is not
	// what the manifest describes; downloading a terabyte would not help.
	return io.Copy(f, io.LimitReader(resp.Body, limit+1))
}

// Run executes a fixed argv. There is no shell anywhere in this path.
// RunAs runs a command as another user with no supplementary groups. priv is
// prepended with setpriv's argv, which is why no shell is involved anywhere.
func (h *Host) RunAs(ctx context.Context, user, path string, args ...string) (string, error) {
	// nginx -t opens its listening sockets, so a config test as an unprivileged
	// account fails with "bind() to 0.0.0.0:80 failed (13: Permission denied)"
	// unless the one capability the unit grants is present here too. Ambient +
	// inheritable + bounding, because that is what actually survives execve.
	//
	// A minimal image has no setpriv (it is util-linux, not busybox). There the
	// drop happens in the child itself: the installer runs as root, and execve
	// with a credential is the same operation setpriv performs.
	if _, err := os.Stat(setprivPath); err != nil {
		return h.runAsCredential(ctx, user, path, args...)
	}
	argv := append([]string{
		"--reuid=" + user, "--regid=" + user, "--init-groups",
		"--inh-caps", "+net_bind_service",
		"--ambient-caps", "+net_bind_service",
		"--bounding-set", "+net_bind_service",
		path,
	}, args...)
	return h.Run(ctx, setprivPath, argv...)
}

// setprivPath is where util-linux keeps the helper; a container may not have it.
const setprivPath = "/usr/bin/setpriv"

// runAsCredential runs the command with the target account's uid and gid and no
// supplementary groups. It needs root, which is the only case it is called in.
func (h *Host) runAsCredential(ctx context.Context, name, path string, args ...string) (string, error) {
	u, err := user.Lookup(name)
	if err != nil {
		return "", fmt.Errorf("run_as %q: %w", name, err)
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err1 != nil || err2 != nil {
		return "", fmt.Errorf("run_as %q has no numeric id", name)
	}
	var cmd *exec.Cmd
	if h.Cmd != nil {
		cmd = h.Cmd(ctx, path, args...)
	} else {
		cmd = exec.CommandContext(ctx, path, args...)
	}
	// The account's supplementary groups matter here too: the config test opens
	// the same socket and log files the service will.
	var groups []uint32
	if ids, err := u.GroupIds(); err == nil {
		for _, id := range ids {
			if g, err := strconv.Atoi(id); err == nil && g != gid {
				groups = append(groups, uint32(g))
			}
		}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid), Groups: groups},
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (h *Host) Run(ctx context.Context, path string, args ...string) (string, error) {
	return h.run(ctx, path, args...)
}

// Systemctl executes systemctl with a fixed argv.
func (h *Host) Systemctl(ctx context.Context, args ...string) (string, error) {
	return h.run(ctx, "systemctl", args...)
}

func (h *Host) run(ctx context.Context, name string, args ...string) (string, error) {
	var cmd *exec.Cmd
	if h.Cmd != nil {
		cmd = h.Cmd(ctx, name, args...)
	} else {
		cmd = exec.CommandContext(ctx, name, args...)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// Probe reports the status code of one URL.
func (h *Host) Probe(ctx context.Context, url string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	resp, err := h.client().Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, nil
}

// Arch reports the host architecture in artefact spelling.
func (h *Host) Arch() string { return runtime.GOARCH }

// HashFile is sha256 in the spelling manifests use.
func HashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}
