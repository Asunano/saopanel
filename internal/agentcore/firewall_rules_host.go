package agentcore

//lint:allow-exec the P13-2 firewall write adapter runs only the fixed argv
//lint:allow-exec internal/firewallrules builds: ufw status/allow/deny/delete,
//lint:allow-exec iptables/ip6tables -S/-I/-D with a saopanel marker,
//lint:allow-exec iptables-save/ip6tables-save, netfilter-persistent save and
//lint:allow-exec systemctl is-active, firewall-cmd policy operations and nft
//lint:allow-exec table/chain/rule operations on inet saopanel. The package owns
//lint:allow-exec the allowlist; this adapter is the only place that execs it,
//lint:allow-exec and no request field can supply a program, a token, a shell or
//lint:allow-exec a path.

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
	"saopanel/internal/firewallrules"
)

// agentFirewallRulesHost is the privileged write adapter. It refuses any
// binary, argv or path the package did not name before it starts a process.
type agentFirewallRulesHost struct{}

func newAgentFirewallRulesHost() *agentFirewallRulesHost {
	return &agentFirewallRulesHost{}
}

func (h *agentFirewallRulesHost) LookPath(name string) (string, error) {
	if !firewallrules.AllowedBinary(name) {
		return "", fmt.Errorf("firewall rules: binary %q is not allowed", name)
	}
	return exec.LookPath(name)
}

func (h *agentFirewallRulesHost) Run(ctx context.Context, argv []string) (firewallrules.ExecResult, error) {
	var out firewallrules.ExecResult
	if !firewallrules.AllowedArgv(argv) {
		return out, fmt.Errorf("firewall rules: argv is not an allowed write command")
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

func (h *agentFirewallRulesHost) ReadFile(path string) ([]byte, error) {
	if !firewallrules.ReadablePath(path) {
		return nil, fmt.Errorf("firewall rules: path %q is not allowed", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 64*1024 {
		return nil, errors.New("firewall rules: readable file is too large or not regular")
	}
	return os.ReadFile(path)
}

// WritePersistence saves a captured ruleset into the fixed distro file. It
// never creates /etc/iptables: a missing directory is an honest failure the
// panel reports as "live but not persisted", not something to paper over.
// WriteSysctlFile replaces the one fixed ping drop-in. It does not create
// /etc/sysctl.d when it is missing: that is an honest persistence failure, not
// something to paper over.
func (h *agentFirewallRulesHost) WriteSysctlFile(data []byte) (string, error) {
	const path = "/etc/sysctl.d/99-saopanel.conf"
	if err := writeRulesFile(path, data); err != nil {
		return "", err
	}
	return path, nil
}

// WriteNFTPersistence writes the one fixed nftables fragment. It creates the
// fixed /etc/nftables.d directory when missing but never touches
// /etc/nftables.conf; the persistence check reads that file separately.
func (h *agentFirewallRulesHost) WriteNFTPersistence(data []byte) (string, error) {
	const path = firewallrules.NFTPersistencePath
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := writeRulesFile(path, data); err != nil {
		return "", err
	}
	return path, nil
}

func (h *agentFirewallRulesHost) WritePersistence(name string, data []byte) (string, error) {
	path, err := persistencePath(name)
	if err != nil {
		return "", err
	}
	if !firewallrules.AllowedPersistencePath(path) {
		return "", fmt.Errorf("firewall rules: path %q is not allowed", path)
	}
	if err := writeRulesFile(path, data); err != nil {
		return "", err
	}
	return path, nil
}

// RemoveNFTPersistence deletes the one fixed nftables fragment. It is used only
// by takeover rollback to restore "the fragment did not exist".
func (h *agentFirewallRulesHost) RemoveNFTPersistence() error {
	if err := os.Remove(firewallrules.NFTPersistencePath); err != nil &&
		!errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// RemovePersistence deletes one fixed distro rules file after a rollback proved
// it did not exist before the takeover.
func (h *agentFirewallRulesHost) RemovePersistence(name string) error {
	path, err := persistencePath(name)
	if err != nil {
		return err
	}
	if !firewallrules.AllowedPersistencePath(path) {
		return fmt.Errorf("firewall rules: path %q is not allowed", path)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func persistencePath(name string) (string, error) {
	debian := map[string]string{
		"rules.v4": "/etc/iptables/rules.v4",
		"rules.v6": "/etc/iptables/rules.v6",
	}
	redhat := map[string]string{
		"rules.v4": "/etc/sysconfig/iptables",
		"rules.v6": "/etc/sysconfig/ip6tables",
	}
	want, ok := debian[name]
	if !ok {
		return "", fmt.Errorf("firewall rules: unknown persistence name %q", name)
	}
	if _, err := os.Stat("/etc/iptables"); err == nil {
		return want, nil
	}
	if _, err := os.Stat("/etc/sysconfig"); err == nil {
		return redhat[name], nil
	}
	return "/etc/iptables/" + name, nil
}

func writeRulesFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".saopanel-rules-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o644); err != nil {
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
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	handle, err := os.Open(dir)
	if err != nil {
		return err
	}
	if err := handle.Sync(); err != nil {
		_ = handle.Close()
		return err
	}
	return handle.Close()
}

var _ firewallrules.Host = (*agentFirewallRulesHost)(nil)

// newAgentFirewallServices builds the three P13 services over the one agent
// state directory. It touches no host state until a request arrives.
func newAgentFirewallServices(a *Agent, now func() time.Time) (firewallInventoryService,
	firewallRulesService, *firewallStateStore) {
	state := newFirewallStateStore(agentRoot(a.opts), now)
	meta := newFirewallRuleMetaStore(agentRoot(a.opts), now)
	inventory := newFirewallInventoryManager(a, state, meta)
	return inventory, newFirewallRulesManager(state, meta, inventory), state
}

// newFirewallRulesManager builds the write service. It touches no host state
// until a request arrives. The state store is optional in tests: a nil store
// leaves mode auto and keeps no save history.
func newFirewallRulesManager(state *firewallStateStore,
	meta *firewallRuleMetaStore, inventory *firewallinventory.Manager) *firewallrules.Manager {
	opts := firewallrules.Options{Host: newAgentFirewallRulesHost()}
	if inventory != nil {
		opts.Inspect = inventory.Inspect
	}
	if meta != nil {
		opts.RecordRuleMeta = meta.Upsert
		opts.DeleteRuleMeta = meta.Remove
	}
	if state != nil {
		opts.Mode = state.Mode
		opts.SetMode = func(mode string) (string, error) {
			previous, _, err := state.SetMode(mode)
			return previous, err
		}
		opts.RecordPersist = state.RecordSave
		opts.SaveSnapshot = state.SaveSnapshot
		opts.LastSave = state.LastSave
	}
	return firewallrules.New(opts)
}
