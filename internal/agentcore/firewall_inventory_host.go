package agentcore

//lint:allow-exec fixed read-only argv for the firewall inventory: ufw status,
//lint:allow-exec iptables/ip6tables -S, iptables-save, nft list ruleset,
//lint:allow-exec firewall-cmd --state/--list-all-zones, systemctl is-active/
//lint:allow-exec is-enabled and docker ps. internal/firewallinventory owns the
//lint:allow-exec exact allowlist; this adapter is the only place that execs it.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"saopanel/internal/firewallinventory"
)

// agentFirewallInventoryHost is the privileged read-only adapter. It accepts
// no user argv and never opens a shell.
type agentFirewallInventoryHost struct{}

func newAgentFirewallInventoryHost() *agentFirewallInventoryHost {
	return &agentFirewallInventoryHost{}
}

func (h *agentFirewallInventoryHost) LookPath(name string) (string, error) {
	if !firewallinventory.IsAllowedBinary(name) {
		return "", fmt.Errorf("firewall inventory: binary %q is not allowed", name)
	}
	return exec.LookPath(name)
}

func (h *agentFirewallInventoryHost) Run(ctx context.Context, argv []string) (firewallinventory.ExecResult, error) {
	var out firewallinventory.ExecResult
	if !firewallinventory.ReadOnlyArgv(argv) {
		return out, fmt.Errorf("firewall inventory: argv is not a read command")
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

// ReadFile serves only the fixed persistence/proc paths. A regular file is
// capped at 1 MiB so a corrupted rules file cannot grow the response.
func (h *agentFirewallInventoryHost) ReadFile(path string) ([]byte, error) {
	if !firewallinventory.ReadableFile(path) {
		return nil, fmt.Errorf("firewall inventory: path %q is not allowed", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("firewall inventory: %s is not a regular file", filepath.Base(path))
	}
	if info.Size() > 1<<20 {
		return nil, errors.New("firewall inventory: file is too large")
	}
	return os.ReadFile(path)
}

var _ firewallinventory.Host = (*agentFirewallInventoryHost)(nil)

// newFirewallInventoryManager builds the inventory service. It touches no
// host state until Inspect; a missing binary is discovered there.
func newFirewallInventoryManager(a *Agent, state *firewallStateStore,
	meta *firewallRuleMetaStore) *firewallinventory.Manager {
	hostname := ""
	var now func() time.Time
	if a != nil {
		hostname = a.name
		now = a.opts.Now
	}
	opts := firewallinventory.Options{
		Host:     newAgentFirewallInventoryHost(),
		Now:      now,
		Hostname: hostname,
	}
	if state != nil {
		opts.Mode = state.Mode
	}
	if meta != nil {
		opts.RuleMetadata = meta.Index
		opts.RecordRuleStatuses = meta.RecordStatuses
	}
	return firewallinventory.New(opts)
}
