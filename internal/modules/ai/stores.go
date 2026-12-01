package ai

import (
	"context"
	"time"

	"saopanel/internal/ai/automation"
	aidocs "saopanel/internal/ai/docs"
	"saopanel/internal/ai/mcp"
	"saopanel/internal/ai/observability"
	"saopanel/internal/ai/skills"
	aitools "saopanel/internal/ai/tools"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/invoke"
)

// initStores reuses the history database handle rather than adding four new
// fields to the composition root. AI is only enabled when history was built;
// when it is absent the A4/A5 routes answer 503 and no extra tables are read.
func (m *Module) initStores() {
	if m.deps.History == nil {
		return
	}
	db := m.deps.History.DB()
	w := m.deps.History.Writer()
	m.docs = aidocs.New(db, w, nil)
	m.skills = skills.New(db, w, nil)
	m.stats = observability.New(db, w, nil)

	autoStore := automation.New(db, w, nil)
	survey := automation.DBSurveyor{DB: db, Modules: m.moduleStatus}
	m.auto = &automation.Service{
		Config: autoStore, Docs: m.docs, Survey: survey,
		Notifier: &automation.WebhookNotifier{DB: db},
	}
	m.mcp = m.mcpServer()
}

func (m *Module) mcpServer() *mcp.Server {
	srv := &mcp.Server{Registry: m.reg, Tools: m.visibleTools, Version: "0.1"}
	if m.reg == nil || m.deps.History == nil {
		return srv
	}
	w := m.deps.History.Writer()
	if w == nil {
		srv.Dispatcher = invoke.NewDispatcher(m.reg, m.log(), nil, m.deps.Policy)
		return srv
	}
	appr, err := approval.New(approval.Options{
		DB: m.deps.History.DB(), Writer: w, Logger: m.log(),
	})
	if err != nil {
		m.log().Warn("ai mcp approval service unavailable", "err", err)
		srv.Dispatcher = invoke.NewDispatcher(m.reg, m.log(), nil, m.deps.Policy)
		return srv
	}
	srv.Approvals = appr
	srv.Dispatcher = invoke.NewDispatcher(m.reg, m.log(), appr, m.deps.Policy)
	return srv
}

func (m *Module) moduleStatus() []automation.ModuleStatus {
	if m.reg == nil {
		return []automation.ModuleStatus{}
	}
	menus := m.reg.AllMenus()
	out := make([]automation.ModuleStatus, 0, len(menus))
	for _, menu := range menus {
		out = append(out, automation.ModuleStatus{
			Name: menu.Name, Title: menu.Title, Enabled: menu.Enabled, Health: menu.Health,
		})
	}
	return out
}

func (m *Module) toolFilter(list []aitools.Tool) []aitools.Tool {
	if m.skills == nil {
		return list
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	enabled, err := m.skills.EnabledMap(ctx)
	if err != nil {
		m.log().Warn("ai skills unavailable; keeping the full tool catalogue", "err", err)
		return list
	}
	return skills.Filter(list, enabled)
}

func (m *Module) skillHints() string {
	if m.skills == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	list, err := m.skills.List(ctx)
	if err != nil {
		return ""
	}
	return skills.PromptHints(list)
}

func (m *Module) visibleTools() ([]aitools.Tool, error) {
	list, err := aitools.List(m.reg, m.deps.Policy)
	if err != nil {
		return nil, err
	}
	return m.toolFilter(list), nil
}

func (m *Module) automationLoop() {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	// Run one immediate check: a panel restarted after 08:00 should catch up
	// instead of silently missing its daily report.
	m.automationTick()
	for {
		select {
		case <-m.stop:
			return
		case <-tick.C:
			m.automationTick()
		}
	}
}

func (m *Module) automationTick() {
	if m.auto == nil {
		return
	}
	now := time.Now()
	cfg, err := m.auto.Config.Get(context.Background())
	if err != nil || !automation.Due(now, cfg) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	res, err := m.auto.Run(ctx)
	if err != nil {
		m.log().Warn("ai daily inspection failed", "err", err)
		return
	}
	m.log().Info("ai daily inspection stored", "doc", res.DocID, "health", res.Report.Health)
}
