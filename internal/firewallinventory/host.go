package firewallinventory

// The Host interface is the only side effect boundary. This package can ask
// for a read-only command, a binary lookup or a whitelisted file; it cannot
// ask for a write, a shell or an arbitrary path. The agentcore adapter is the
// other half of that contract and rejects any argv ReadOnlyArgv does not name.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"saopanel/internal/firewallstate"
)

// ExecResult is one fixed-argv process run. A non-zero exit is data, not a
// transport error.
type ExecResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// Host is implemented by internal/agentcore. Tests inject a map-backed fake.
type Host interface {
	LookPath(name string) (string, error)
	Run(ctx context.Context, argv []string) (ExecResult, error)
	ReadFile(path string) ([]byte, error)
}

// Options configures a Manager. The zero value is not usable because every
// operation needs a Host.
type Options struct {
	Host     Host
	Now      func() time.Time
	Hostname string
	// CommandTimeout bounds one process. Zero selects 8s.
	CommandTimeout time.Duration
	// Mode returns the persisted management mode
	// (auto|ufw|iptables|ip6tables|firewalld|nftables).
	// Nil is auto.
	Mode func() string
	// RuleMetadata returns the panel-owned per-marker metadata. Nil means the
	// inventory shows host facts only.
	RuleMetadata func() map[string]firewallstate.RuleMeta
	// RecordRuleStatuses stores the statuses one scan observed. Nil keeps the
	// inventory read-only; an error is one warning, never a failed inventory.
	RecordRuleStatuses func(map[string]string) error
}

// Manager performs one inventory at a time. It keeps no state: every call
// reads the host so the panel never renders a stale firewall.
type Manager struct {
	opts Options
}

// New builds a manager. It runs no command until Inspect.
func New(o Options) *Manager {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.CommandTimeout <= 0 {
		o.CommandTimeout = 8 * time.Second
	}
	return &Manager{opts: o}
}

// allowedBinaries is the closed set the agent may execute. A new backend adds
// its binary here and to ReadOnlyArgv, never a free-form command.
var allowedBinaries = map[string]bool{
	"ufw": true, "iptables": true, "ip6tables": true,
	"iptables-save": true, "ip6tables-save": true,
	"nft": true, "firewall-cmd": true, "systemctl": true, "docker": true,
	"ss": true,
}

// serviceUnits is the closed unit set for systemctl is-active/is-enabled.
var serviceUnits = map[string]bool{
	"ufw": true, "firewalld": true, "nftables": true,
	"netfilter-persistent": true, "iptables": true,
}

// IsAllowedBinary reports whether the inventory may look up name.
func IsAllowedBinary(name string) bool { return allowedBinaries[name] }

// ReadOnlyArgv reports whether argv is exactly one of the inventory's read
// commands. It is deliberately an exact match, not a flag blacklist: a typo or
// a future subcommand fails closed.
func ReadOnlyArgv(argv []string) bool {
	if len(argv) == 0 || !allowedBinaries[argv[0]] {
		return false
	}
	switch argv[0] {
	case "ufw":
		return equal(argv, "ufw", "--version") ||
			equal(argv, "ufw", "status", "verbose") ||
			equal(argv, "ufw", "status", "numbered")
	case "iptables", "ip6tables":
		return equal(argv, argv[0], "-S") || equal(argv, argv[0], "--version")
	case "iptables-save", "ip6tables-save":
		return len(argv) == 1
	case "nft":
		return equal(argv, "nft", "--version") ||
			equal(argv, "nft", "-j", "list", "ruleset") ||
			equal(argv, "nft", "list", "ruleset", "-a")
	case "firewall-cmd":
		return len(argv) == 2 && (argv[1] == "--state" || argv[1] == "--version" ||
			argv[1] == "--list-all-zones" || argv[1] == "--get-default-zone") ||
			equal(argv, "firewall-cmd", "--permanent", "--list-all-policies")
	case "systemctl":
		return len(argv) == 3 && (argv[1] == "is-active" || argv[1] == "is-enabled") &&
			serviceUnits[argv[2]]
	case "docker":
		return equal(argv, "docker", "--version") ||
			equal(argv, "docker", "ps", "--no-trunc", "--format", "{{json .}}") ||
			equal(argv, "docker", "ps", "--format", "{{json .}}")
	case "ss":
		return equal(argv, "ss", "-lntup")
	}
	return false
}

func equal(argv []string, want ...string) bool {
	if len(argv) != len(want) {
		return false
	}
	for i := range want {
		if argv[i] != want[i] {
			return false
		}
	}
	return true
}

// readableFiles is the closed file set. /proc entries are runtime facts; the
// /etc entries are persistence configuration that cannot be inferred from a
// binary or a runtime ruleset.
var readableFiles = map[string]bool{
	"/proc/net/ip_tables_names":               true,
	"/proc/net/ip6_tables_names":              true,
	"/proc/net/tcp":                           true,
	"/proc/net/tcp6":                          true,
	"/proc/net/udp":                           true,
	"/proc/net/udp6":                          true,
	"/proc/sys/net/ipv4/ip_forward":           true,
	"/proc/sys/net/ipv4/icmp_echo_ignore_all": true,
	"/proc/sys/net/ipv6/icmp_echo_ignore_all": true,
	"/etc/ufw/ufw.conf":                       true,
	"/etc/iptables/rules.v4":                  true,
	"/etc/iptables/rules.v6":                  true,
	"/etc/sysconfig/iptables":                 true,
	"/etc/sysconfig/ip6tables":                true,
	"/etc/nftables.conf":                      true,
}

// ReadableFile reports whether the inventory may read path. No path is built
// from user input.
func ReadableFile(path string) bool { return readableFiles[path] }

// run executes one allowed command and translates a missing binary into a
// short error. A non-zero exit stays in the result.
func (m *Manager) run(ctx context.Context, argv ...string) (ExecResult, error) {
	if m.opts.Host == nil {
		return ExecResult{}, fmt.Errorf("firewall inventory: host is not wired")
	}
	if !ReadOnlyArgv(argv) {
		return ExecResult{}, fmt.Errorf("firewall inventory: refusing non-read command %q",
			strings.Join(argv, " "))
	}
	runCtx, cancel := context.WithTimeout(ctx, m.opts.CommandTimeout)
	defer cancel()
	return m.opts.Host.Run(runCtx, argv)
}

// lookPath reports an installed binary without treating it as active.
func (m *Manager) lookPath(name string) bool {
	if m.opts.Host == nil || !IsAllowedBinary(name) {
		return false
	}
	_, err := m.opts.Host.LookPath(name)
	return err == nil
}

// readFile returns "" when the file is absent or unreadable. Persistence is a
// best-effort fact; a missing file must not fail the inventory.
func (m *Manager) readFile(path string) string {
	if m.opts.Host == nil || !ReadableFile(path) {
		return ""
	}
	raw, err := m.opts.Host.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(raw)
}

// serviceState returns is-active and is-enabled; either may be unknown.
func (m *Manager) serviceState(ctx context.Context, unit string) (active, enabled bool) {
	if !serviceUnits[unit] || !m.lookPath("systemctl") {
		return false, false
	}
	active = m.systemctlState(ctx, "is-active", unit, "active")
	enabled = m.systemctlState(ctx, "is-enabled", unit, "enabled")
	return active, enabled
}

func (m *Manager) systemctlState(ctx context.Context, verb, unit, want string) bool {
	res, err := m.run(ctx, "systemctl", verb, unit)
	return err == nil && res.ExitCode == 0 && strings.TrimSpace(res.Stdout) == want
}
