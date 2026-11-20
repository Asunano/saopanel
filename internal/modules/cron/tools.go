package cron

// The assistant's view of the module: read the schedule, and the six operations
// that change it. Coverage is the point (05 red line 10): a module the panel can
// click and the assistant cannot is a half-finished module.
//
// The write tools are declared with RiskWrite, so the loop asks a human before
// any of them runs. They declare no filesystem roots because they touch none:
// a task is a row, and the row runs as an argv.

import (
	"context"
	"encoding/json"

	cronstore "saopanel/internal/cron/store"
	"saopanel/pkg/tool"
)

func (m *Module) Tools() []tool.Tool {
	return []tool.Tool{
		m.listTool(), m.historyTool(), m.createTool(),
		m.updateTool(), m.deleteTool(), m.enableTool(), m.runTool(),
	}
}

func mustJSON(s string) json.RawMessage { return json.RawMessage(s) }

func (m *Module) listTool() tool.Tool {
	return tool.Tool{
		Name: "cron.list", Title: "列出计划任务", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "列出计划任务",
		Schema: mustJSON(`{"type":"object","properties":{}}`),
		Call: func(ctx context.Context, _ json.RawMessage) (any, error) {
			return m.List(ctx)
		},
	}
}

func (m *Module) historyTool() tool.Tool {
	return tool.Tool{
		Name: "cron.history", Title: "任务运行历史", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "运行历史",
		Schema: mustJSON(`{"type":"object","required":["id"],"properties":{"id":{"type":"string"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				ID    string `json:"id"`
				Limit int    `json:"limit"` // optional; the schema keeps it out of the catalogue
			}
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			return m.History(ctx, a.ID, a.Limit)
		},
	}
}

// taskSchema is shared by create and update: the same fields, the same rules.
const taskSchema = `{"type":"object","properties":{
	"id":{"type":"string"},"name":{"type":"string"},
	"expr":{"type":"string"},"command":{"type":"string","description":"argv"},
	"backend":{"type":"string","enum":["internal","system"]},
	"overlap":{"type":"string","enum":["skip","allow"]},
	"catch_up":{"type":"boolean"},"timeout_sec":{"type":"integer"},
	"enabled":{"type":"boolean"}}}`

func (m *Module) createTool() tool.Tool {
	return tool.Tool{
		Name: "cron.create", Title: "新建计划任务", Risk: tool.RiskWrite, Idempotent: false,
		Desc:   "新建计划任务",
		Schema: mustJSON(taskSchema),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var t cronstore.Task
			if err := json.Unmarshal(raw, &t); err != nil {
				return nil, err
			}
			// run_as is not in the schema, but "not advertised" is not a gate.
			if t.RunAs != "" {
				return nil, ErrRootNeedsHuman
			}
			t.Enabled = true
			return m.Save(ctx, t)
		},
	}
}

func (m *Module) updateTool() tool.Tool {
	return tool.Tool{
		Name: "cron.update", Title: "修改计划任务", Risk: tool.RiskWrite, Idempotent: true,
		Desc: "修改任务",
		// Update takes the same fields as create, minus the ones it must not move.
		Schema: mustJSON(`{"type":"object","required":["id"],"properties":{"id":{"type":"string"},"name":{"type":"string"},"expr":{"type":"string"},"command":{"type":"string"},"enabled":{"type":"boolean"},"catch_up":{"type":"boolean"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var patch struct {
				ID         string  `json:"id"`
				Name       *string `json:"name"`
				Expr       *string `json:"expr"`
				Command    *string `json:"command"`
				Overlap    *string `json:"overlap"`
				CatchUp    *bool   `json:"catch_up"`
				TimeoutSec *int    `json:"timeout_sec"`
				Enabled    *bool   `json:"enabled"`
			}
			if err := json.Unmarshal(raw, &patch); err != nil {
				return nil, err
			}
			t, err := m.deps.Store.Get(ctx, patch.ID)
			if err != nil {
				return nil, err
			}
			if t.RunAs == cronstore.RunAsRoot {
				return nil, ErrRootNeedsHuman
			}
			if patch.Name != nil {
				t.Name = *patch.Name
			}
			if patch.Expr != nil {
				t.Expr = *patch.Expr
			}
			if patch.Command != nil {
				t.Command = *patch.Command
			}
			if patch.Overlap != nil {
				t.Overlap = cronstore.Overlap(*patch.Overlap)
			}
			if patch.CatchUp != nil {
				t.CatchUp = *patch.CatchUp
			}
			if patch.TimeoutSec != nil {
				t.TimeoutSec = *patch.TimeoutSec
			}
			if patch.Enabled != nil {
				t.Enabled = *patch.Enabled
			}
			return m.Save(ctx, t)
		},
	}
}

func (m *Module) deleteTool() tool.Tool {
	return tool.Tool{
		Name: "cron.delete", Title: "删除计划任务", Risk: tool.RiskDestructive, Idempotent: true,
		Desc:   "删除计划任务",
		Schema: mustJSON(`{"type":"object","required":["id"],"properties":{"id":{"type":"string"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct{ ID string }
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			return map[string]any{"deleted": a.ID}, m.Delete(ctx, a.ID)
		},
	}
}

func (m *Module) enableTool() tool.Tool {
	return tool.Tool{
		Name: "cron.enable", Title: "启用或停用任务", Risk: tool.RiskWrite, Idempotent: true,
		Desc:   "启用或停用任务",
		Schema: mustJSON(`{"type":"object","required":["id","enabled"],"properties":{"id":{"type":"string"},"enabled":{"type":"boolean"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				ID      string `json:"id"`
				Enabled bool   `json:"enabled"`
			}
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			return m.Toggle(ctx, a.ID, a.Enabled)
		},
	}
}

func (m *Module) runTool() tool.Tool {
	return tool.Tool{
		Name: "cron.run", Title: "立即运行任务", Risk: tool.RiskWrite, Idempotent: false,
		Desc:   "立即运行一次",
		Schema: mustJSON(`{"type":"object","required":["id"],"properties":{"id":{"type":"string"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct{ ID string }
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			t, err := m.deps.Store.Get(ctx, a.ID)
			if err != nil {
				return nil, err
			}
			if t.RunAs == cronstore.RunAsRoot {
				return nil, ErrRootNeedsHuman
			}
			return m.RunNow(ctx, a.ID)
		},
	}
}
