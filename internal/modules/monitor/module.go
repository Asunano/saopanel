// Package monitor owns durable host metric history, threshold alert rules,
// alert events and webhook notification channels.
//
// The live snapshot stays in nodehub. This module samples that snapshot once a
// minute into SQLite, so a page reload survives an agent reconnect and a seven
// day chart does not depend on an in-memory ring.
package monitor

import (
	"context"
	"database/sql"
	"log/slog"
	"sync"
	"time"

	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/registry"
	"saopanel/internal/core/rt"
	"saopanel/internal/metrics"
	"saopanel/pkg/tool"
)

// Name is the module id and HTTP mount (/api/monitor).
const Name = "monitor"

// Deps wires storage and cadence. DB is nil for `module list`; the module then
// refuses requests instead of pretending an empty database is healthy.
type Deps struct {
	DB             *sql.DB
	Writer         metrics.Execer
	Logger         *slog.Logger
	SampleInterval time.Duration
	EvalInterval   time.Duration
	Now            func() time.Time
	// Notifier overrides the webhook tester in tests. Nil builds the default
	// metrics.Notifier with the production SSRF-safe client.
	Notifier ChannelTester
}

// ChannelTester is the notification test surface used by channel tools and
// the HTTP test endpoint. *metrics.Notifier implements it.
type ChannelTester interface {
	Test(context.Context, metrics.Channel) error
}

// NodeLister is the nodehub read surface used by the sampler and overview.
type NodeLister interface {
	List() []nodehub.NodeView
}

// Module implements registry.Module.
type Module struct {
	deps  Deps
	store *metrics.Store

	mu     sync.RWMutex
	nodes  NodeLister
	cancel context.CancelFunc

	sampler   *metrics.Sampler
	evaluator *metrics.Evaluator
}

// New builds the module. The node list is attached after the hub exists.
func New(d Deps) *Module {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	m := &Module{deps: d}
	if d.DB != nil {
		m.store = metrics.NewStore(d.DB, d.Writer)
	}
	return m
}

func (*Module) Name() string { return Name }

func (*Module) Meta() registry.Meta {
	return registry.Meta{Title: "监控", Icon: "speedometer", Order: 30, Group: "概览"}
}

func (*Module) Depends() []string                 { return nil }
func (*Module) Register(*registry.Registry) error { return nil }

// Start launches the sampler and alert evaluator. Both handle a nil node list:
// startup calls Start before handOverNode, so the first tick may be empty.
func (m *Module) Start(context.Context) error {
	if m.store == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		return nil
	}
	// Start's ctx is the 30s supervisor start budget; it is cancelled as soon
	// as Start returns. The sampler and evaluator are process-lifetime loops,
	// so they own a background context that Stop can cancel explicitly.
	runCtx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.sampler = &metrics.Sampler{
		Store: m.store, List: m.listNodes, Logger: m.deps.Logger,
		Interval: m.deps.SampleInterval, Now: m.deps.Now,
	}
	m.evaluator = &metrics.Evaluator{
		Store: m.store, List: m.listNodes, Notifier: metrics.NewNotifier(nil),
		Logger: m.deps.Logger, Interval: m.deps.EvalInterval, Now: m.deps.Now,
	}
	rt.Go("monitor.sample", func(context.Context) { m.sampler.Run(runCtx) })
	rt.Go("monitor.alerts", func(context.Context) { m.evaluator.Run(runCtx) })
	return nil
}

func (m *Module) Stop(context.Context) error {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.mu.Unlock()
	return nil
}

// SetNodes attaches the hub. It is safe before or after Start.
func (m *Module) SetNodes(n NodeLister) {
	m.mu.Lock()
	m.nodes = n
	m.mu.Unlock()
}

func (m *Module) listNodes() []nodehub.NodeView {
	m.mu.RLock()
	n := m.nodes
	m.mu.RUnlock()
	if n == nil {
		return nil
	}
	return n.List()
}

func (m *Module) markAlertClosed(ruleID, nodeID string) {
	m.mu.RLock()
	e := m.evaluator
	m.mu.RUnlock()
	if e != nil {
		e.MarkClosed(ruleID, nodeID)
	}
}

func (m *Module) ready() error {
	if m.store == nil {
		return metrics.CodeError("monitor_unavailable", "监控存储未接线")
	}
	return nil
}

func (m *Module) channelTester() ChannelTester {
	if m.deps.Notifier != nil {
		return m.deps.Notifier
	}
	return metrics.NewNotifier(nil)
}

// Routes declares the built-in monitor page.
func (*Module) Routes() []registry.Route {
	return []registry.Route{{
		Path: "/monitor", Title: "监控", Kind: registry.RouteBuiltin, Component: "monitor",
	}}
}

// Resources declares no host access: sampling reads the hub, not /proc.
func (*Module) Resources() tool.Resources { return tool.Resources{} }
