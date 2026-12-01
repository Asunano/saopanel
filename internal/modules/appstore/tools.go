package appstore

// Tools for the AI (05 red line 10: a module without tools is invisible to it).
// install and uninstall are write-risk, so the loop asks a human before either
// one runs.

import (
	"context"
	"encoding/json"
	"fmt"

	"saopanel/pkg/tool"
)

func (m *Module) Tools() []tool.Tool {
	return []tool.Tool{
		m.listTool(), m.statusTool(), m.installTool(), m.uninstallTool(),
		m.refreshTool(), m.upgradeTool(),
		m.startTool(), m.stopTool(), m.restartTool(),
	}
}

func mustJSON(s string) json.RawMessage { return json.RawMessage(s) }

func (m *Module) listTool() tool.Tool {
	return tool.Tool{
		Name: "appstore.list", Title: "列出应用", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "列出商店里的应用、版本与安装状态",
		Schema: mustJSON(`{"type":"object","properties":{}}`),
		Call: func(ctx context.Context, _ json.RawMessage) (any, error) {
			if m.deps.State == nil {
				return nil, fmt.Errorf("app store is not wired")
			}
			return m.List(ctx)
		},
	}
}

func (m *Module) statusTool() tool.Tool {
	return tool.Tool{
		Name: "appstore.status", Title: "应用状态", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "查看某个应用是否已安装、是否在运行",
		Schema: mustJSON(`{"type":"object","required":["id"],"properties":{"id":{"type":"string"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct{ ID string }
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			rec, ok := m.stateOf(ctx, a.ID)
			if !ok {
				return map[string]any{"id": a.ID, "state": "not_installed"}, nil
			}
			return rec, nil
		},
	}
}

func (m *Module) installTool() tool.Tool {
	return tool.Tool{
		Name: "appstore.install", Title: "安装应用", Risk: tool.RiskWrite,
		Desc:   "下载并安装一个应用（静态包，systemd 托管）",
		Schema: mustJSON(`{"type":"object","required":["id"],"properties":{"id":{"type":"string"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct{ ID string }
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			mf, ok, err := m.find(a.ID)
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, fmt.Errorf("no manifest for %s", a.ID)
			}
			if err := m.install(ctx, mf); err != nil {
				return nil, err
			}
			rec, _ := m.stateOf(ctx, a.ID)
			return rec, nil
		},
	}
}

func (m *Module) uninstallTool() tool.Tool {
	return tool.Tool{
		Name: "appstore.uninstall", Title: "卸载应用", Risk: tool.RiskWrite,
		Desc:   "卸载应用：只删 manifest 列出的运行时，站点数据不动",
		Schema: mustJSON(`{"type":"object","required":["id"],"properties":{"id":{"type":"string"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct{ ID string }
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			mf, ok, err := m.find(a.ID)
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, fmt.Errorf("no manifest for %s", a.ID)
			}
			if err := m.uninstall(ctx, mf); err != nil {
				return nil, err
			}
			return map[string]any{"id": a.ID, "state": "not_installed"}, nil
		},
	}
}

func (m *Module) refreshTool() tool.Tool {
	return tool.Tool{
		Name: "appstore.refresh", Title: "刷新应用索引", Risk: tool.RiskWrite,
		Desc:   "下载并验证签名应用索引，成功后热切换商店清单；失败保留旧缓存",
		Schema: mustJSON(`{"type":"object","properties":{}}`),
		Call: func(ctx context.Context, _ json.RawMessage) (any, error) {
			return m.refreshIndex(ctx)
		},
	}
}

func (m *Module) upgradeTool() tool.Tool {
	return tool.Tool{
		Name: "appstore.upgrade", Title: "升级应用", Risk: tool.RiskWrite,
		Desc:   "当索引版本与已安装版本不同时，用现有安装 job 执行升级",
		Schema: mustJSON(`{"type":"object","required":["id"],"properties":{"id":{"type":"string"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct{ ID string }
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			return m.upgrade(ctx, a.ID)
		},
	}
}
