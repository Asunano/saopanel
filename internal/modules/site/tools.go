package site

// The assistant's view of the module.
//
// Three tools, the same three the page uses: list, apply (create or update),
// delete. The agent's own site.read/apply/delete are not exposed here - they
// take a rendered config, and a model that can hand nginx an arbitrary file is
// a model that can take the panel's sites down. The panel renders; the
// assistant chooses.

import (
	"context"
	"encoding/json"

	sitemodel "saopanel/internal/site"
	"saopanel/pkg/tool"
)

func (m *Module) Tools() []tool.Tool {
	return []tool.Tool{m.listTool(), m.applyTool(), m.deleteTool()}
}

const siteSchema = `{"type":"object","required":["id","domains"],"properties":{
	"id":{"type":"string","description":"1-32 lowercase letters, digits or hyphens"},
	"name":{"type":"string"},
	"domains":{"type":"array","items":{"type":"string"},"description":"at most 16 hostnames"},
	"root":{"type":"string","description":"defaults to <web root>/<id>"},
	"runtime":{"type":"string","enum":["static"]}}}`

func (m *Module) listTool() tool.Tool {
	return tool.Tool{
		Name: "site.list", Title: "列出站点", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "列出站点模型，以及每个站点在 nginx -T 里是否真的被加载",
		Schema: json.RawMessage(`{"type":"object","properties":{}}`),
		Call: func(ctx context.Context, _ json.RawMessage) (any, error) {
			return m.List(ctx)
		},
	}
}

func (m *Module) applyTool() tool.Tool {
	return tool.Tool{
		Name: "site.apply", Title: "新建或修改站点", Risk: tool.RiskWrite, Idempotent: false,
		Desc:   "新建或修改一个静态站点：渲染 site-conf、nginx -t 校验、reload；失败自动回滚",
		Schema: json.RawMessage(siteSchema),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in sitemodel.Site
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			v, warnings, err := m.Save(ctx, in)
			if err != nil {
				return nil, err
			}
			return map[string]any{"site": v, "warnings": warnings}, nil
		},
	}
}

func (m *Module) deleteTool() tool.Tool {
	return tool.Tool{
		Name: "site.delete", Title: "删除站点", Risk: tool.RiskDestructive, Idempotent: true,
		Desc:   "删除站点配置与模型；网站目录保留，不删除任何文件内容",
		Schema: json.RawMessage(`{"type":"object","required":["id"],"properties":{"id":{"type":"string"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			if err := m.Delete(ctx, a.ID); err != nil {
				return nil, err
			}
			return map[string]any{"deleted": a.ID}, nil
		},
	}
}
