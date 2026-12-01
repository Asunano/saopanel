// Package security is the security center.
//
// Observation reads /proc, the SSH daemon configuration, certificate metadata
// and firewall configuration files. SSH hardening is the one write surface: the
// module validates and confirms a typed request, while the root agent performs
// every file mutation and sshd/systemctl call. This package never edits sshd
// config or runs a privileged command itself.
package security

import (
	"context"
	"database/sql"
	"log/slog"
	"sync"
	"time"

	"saopanel/internal/core/registry"
	"saopanel/internal/paths"
	"saopanel/pkg/tool"
)

// Name is the module id. It is also the HTTP mount (/api/security).
const Name = "security"

// ToolNamespace is the short namespace the read-only tools live under. The
// registry permits a non-menu provider namespace, and sec.* is the name the
// plan and the operator-facing docs use.
const ToolNamespace = "sec"

// Queryer is the read-only database surface the security center uses. It is an
// interface so the collectors can be tested with a real SQLite handle or a
// fake, and so this file never imports database/sql together with net/http.
type Queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Deps wires the module. The zero value is legal: module list never serves a
// request, and every collector degrades to "unavailable" rather than guessing.
type Deps struct {
	DB           Queryer
	DataDir      string
	PanelListen  string
	ProcRoot     string
	SSHConfigDir string
	// FirewallRoot prefixes firewall paths. Empty means the host root; tests
	// point it at a fixture tree so they never read the real /etc.
	FirewallRoot string
	Now          func() time.Time
	Logger       *slog.Logger
}

// Module implements registry.Module.
type Module struct {
	mu                sync.RWMutex
	deps              Deps
	reg               *registry.Registry
	call              Caller
	firewallAuditSeen map[string]string
	firewallPlans     map[string]firewallPlanCache
}

// New builds a module with explicit dependencies. The registry uses the zero
// value plus SetRuntime, because the database handle does not exist when the
// module table is declared.
func New(d Deps) *Module { return &Module{deps: d} }

func (*Module) Name() string { return Name }

// Meta drives the sidebar entry.
func (*Module) Meta() registry.Meta {
	return registry.Meta{Title: "安全", Icon: "shield", Order: 140, Group: "安全"}
}

func (*Module) Depends() []string { return nil }

// Register publishes the read-only tools under sec.*. They are a provider
// namespace rather than module tools because the registry requires module
// tools to be named security.*, while the public contract is sec.*.
func (m *Module) Register(r *registry.Registry) error {
	m.reg = r
	tools := append(m.readTools(), m.extraTools()...)
	return r.RegisterToolProvider(ToolNamespace, tools...)
}

func (*Module) Start(context.Context) error { return nil }
func (*Module) Stop(context.Context) error  { return nil }

// Routes declares the built-in security page.
func (*Module) Routes() []registry.Route {
	return []registry.Route{{
		Path:      "/security",
		Title:     "安全",
		Kind:      registry.RouteBuiltin,
		Component: "security",
	}}
}

// SetRuntime supplies the services that only exist after the panel database is
// open. It is called once during startup, before the HTTP server accepts work.
func (m *Module) SetRuntime(db Queryer, dataDir, listen string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deps.DB = db
	m.deps.DataDir = dataDir
	m.deps.PanelListen = listen
}

// Tools returns nil: the sec.* tools are registered through RegisterToolProvider.
// Keeping this method documents the exception instead of silently omitting it.
func (*Module) Tools() []tool.Tool { return nil }

// Resources declares the local read-only surface the collectors touch. The SSH
// write root belongs to the agent, not to this panel process.
func (*Module) Resources() tool.Resources {
	return tool.Resources{
		Binaries: []string{
			"/usr/sbin/ufw", "/usr/bin/ufw",
			"/usr/sbin/firewall-cmd", "/usr/bin/firewall-cmd",
			"/usr/sbin/nft", "/usr/bin/nft",
			"/usr/sbin/iptables", "/usr/bin/iptables",
			"/usr/sbin/ip6tables", "/usr/bin/ip6tables",
		},
		Roots: []string{
			"/proc",
			"/etc/ssh",
			"/etc/ufw",
			"/etc/firewalld",
			"/etc/nftables.conf",
			"/etc/iptables",
			"/etc/sysconfig/iptables",
			paths.Data(),
			paths.State(),
		},
	}
}

// config returns a consistent snapshot with production defaults filled in.
func (m *Module) config() Deps {
	m.mu.RLock()
	d := m.deps
	m.mu.RUnlock()
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.ProcRoot == "" {
		d.ProcRoot = "/proc"
	}
	if d.SSHConfigDir == "" {
		d.SSHConfigDir = "/etc/ssh"
	}
	if d.DataDir == "" {
		d.DataDir = paths.Data()
	}
	return d
}

func (m *Module) isDisabled() bool {
	if m.reg == nil {
		return false
	}
	return m.reg.IsDisabled(Name)
}
