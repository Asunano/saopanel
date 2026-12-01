// Package logs is the 日志 module: registered sources, an incremental tail over
// SSE, a bounded query, and error aggregation.
//
// Two source kinds exist:
//
//	file     — the panel's own files, site logs; read with a bounded tail
//	journal  — systemd units; queried with a fixed argv journalctl call
//
// There is no shell and no "read the whole file": every path here reads at most
// a few hundred lines from the end, which is what keeps a 10MB log from
// becoming a 10MB heap allocation (05 §M1-B).
package logs

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/registry"
	"saopanel/internal/loglife"
	"saopanel/internal/selfbackup"
	"saopanel/pkg/tool"
)

// Name is the module id.
const Name = "logs"

// Source kinds.
const (
	KindFile    = "file"
	KindJournal = "journal"
)

// Source is one registered log.
type Source struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Kind  string `json:"kind"`
	Path  string `json:"path,omitempty"`
	Unit  string `json:"unit,omitempty"`
	// SiteID and Stream identify a site log for the site's Logs tab. They are
	// metadata only: the path is still the only thing this module reads.
	SiteID string `json:"site_id,omitempty"`
	Stream string `json:"stream,omitempty"` // access | error
}

// Deps wires the module.
type Deps struct {
	Sources    []Source
	SiteLogDir string
	Logger     *slog.Logger
}

// Module implements registry.Module.
type Module struct {
	log        *slog.Logger
	mu         sync.RWMutex
	sources    map[string]Source
	order      []string
	siteLogDir string
	life       *loglife.Manager
	backups    *selfbackup.Service
	audit      *audit.SQLSink
	reg        *registry.Registry
}

// New builds the module with its registered sources.
func New(d Deps) *Module {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	m := &Module{log: d.Logger, sources: make(map[string]Source)}
	if d.SiteLogDir != "" {
		m.siteLogDir = d.SiteLogDir
	}
	for _, s := range d.Sources {
		_ = m.AddSource(s)
	}
	m.discoverSiteSources()
	return m
}

// AddSource registers one log source. The id is its stable handle in URLs.
func (m *Module) AddSource(s Source) error {
	switch s.Kind {
	case KindFile:
		if s.Path == "" || !filepath.IsAbs(s.Path) {
			return fmt.Errorf("logs: source %q needs an absolute path", s.ID)
		}
	case KindJournal:
		if s.Unit == "" {
			return fmt.Errorf("logs: source %q needs a unit", s.ID)
		}
	default:
		return fmt.Errorf("logs: source %q has unknown kind %q", s.ID, s.Kind)
	}
	if s.ID == "" || strings.ContainsAny(s.ID, "/ ") {
		return fmt.Errorf("logs: invalid source id %q", s.ID)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, dup := m.sources[s.ID]; !dup {
		m.order = append(m.order, s.ID)
	}
	m.sources[s.ID] = s
	return nil
}

func (m *Module) source(id string) (Source, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sources[id]
	return s, ok
}

// SetLifecycle attaches the in-process rotation manager. Called once at
// startup, after the registry is built; nil makes the HTTP surface answer
// lifecycle_unavailable instead of pretending rotation is configured.
func (m *Module) SetLifecycle(v *loglife.Manager) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.life = v
}

// SetBackups attaches the panel self-backup service.
func (m *Module) SetBackups(v *selfbackup.Service) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.backups = v
}

// SetAudit attaches the hash-chained audit reader.
func (m *Module) SetAudit(v *audit.SQLSink) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.audit = v
}

func (m *Module) lifecycle() *loglife.Manager {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.life
}

func (m *Module) backupService() *selfbackup.Service {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.backups
}

func (m *Module) auditSink() *audit.SQLSink {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.audit
}

// Sources lists the registered sources in registration order.
func (m *Module) Sources() []Source {
	m.discoverSiteSources()
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Source, 0, len(m.order))
	for _, id := range m.order {
		out = append(out, m.sources[id])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (m *Module) Name() string { return Name }

func (m *Module) Meta() registry.Meta {
	return registry.Meta{Title: "日志", Icon: "file-text", Order: 70, Group: "运维"}
}

func (m *Module) Depends() []string { return nil }

// Register captures the registry so backup.* can resolve site/database tools
// at call time, then publishes the menu-less backup namespace. Order does not
// matter: the delegated tools only have to exist when a backup.* call runs.
func (m *Module) Register(r *registry.Registry) error {
	if r == nil {
		return fmt.Errorf("logs: registry is nil")
	}
	m.mu.Lock()
	m.reg = r
	m.mu.Unlock()
	return r.RegisterToolProvider(backupProvider, m.backupTools()...)
}

func (m *Module) Start(context.Context) error { return nil }
func (m *Module) Stop(context.Context) error  { return nil }

func (m *Module) Routes() []registry.Route {
	return []registry.Route{{Path: "/logs", Title: "日志", Kind: registry.RouteBuiltin, Component: "logs"}}
}

// Resources declares the log surface as managed-only: the panel reads its own
// journal and the site log directory, never anything it was not handed. The
// tools are read-risk, so the projection shows them readonly (08 §6 ②).
func (m *Module) Resources() tool.Resources {
	return tool.Resources{Roots: []string{policy.PlaceholderManaged}}
}

// Tools exposes the read-only log surface.
func (m *Module) Tools() []tool.Tool {
	return []tool.Tool{m.sourcesTool(), m.queryTool(), m.errorsTool(), m.summaryTool()}
}

// DefaultSources is what a stock panel registers: its own journal, the agent,
// and the site log directory when it exists.
func DefaultSources(dataDir string) []Source {
	return DefaultSourcesWithSiteLogs(dataDir, "")
}

// DefaultSourcesWithSiteLogs includes the per-site access/error files. The
// site log directory is separate from dataDir because nginx runs as the
// service account and writes under the layout's site log slot (paths.SiteLogs).
func DefaultSourcesWithSiteLogs(logRoot, siteLogDir string) []Source {
	return defaultSources(logRoot, siteLogDir, journalUsable())
}

// journalUsable reports whether this process can read the host journal. A
// container has no /run/systemd/system even when journalctl is on PATH, and
// registering the source anyway only produces a permanently disconnected tail.
func journalUsable() bool {
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return false
	}
	_, err := exec.LookPath("journalctl")
	return err == nil
}

func defaultSources(logRoot, siteLogDir string, journals bool) []Source {
	out := []Source{}
	if journals {
		out = append(out,
			Source{ID: "panel", Title: "面板", Kind: KindJournal, Unit: "saopanel"},
			Source{ID: "agent", Title: "节点 agent", Kind: KindJournal, Unit: "saopanel-agent"},
		)
	}
	// App logs live in <log root>/apps/<id>.log (path-model §6). The site log
	// directory is scanned separately because its files are named per site.
	for _, dir := range []string{filepath.Join(logRoot, "apps")} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".log") {
				continue
			}
			id := strings.TrimSuffix(e.Name(), ".log")
			out = append(out, Source{ID: id, Title: e.Name(), Kind: KindFile, Path: filepath.Join(dir, e.Name())})
		}
	}
	out = append(out, scanSiteLogs(siteLogDir)...)
	return out
}

func scanSiteLogs(dir string) []Source {
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []Source
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		var stream string
		switch {
		case strings.HasSuffix(name, ".access.log"):
			stream = "access"
		case strings.HasSuffix(name, ".error.log"):
			stream = "error"
		default:
			continue
		}
		siteID := strings.TrimSuffix(strings.TrimSuffix(name, ".log"), "."+stream)
		out = append(out, Source{
			ID:     siteID + "-" + stream,
			Title:  name,
			Kind:   KindFile,
			Path:   filepath.Join(dir, name),
			SiteID: siteID,
			Stream: stream,
		})
	}
	return out
}

func (m *Module) discoverSiteSources() {
	for _, s := range scanSiteLogs(m.siteLogDir) {
		_ = m.AddSource(s)
	}
}
