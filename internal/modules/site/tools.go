package site

// The assistant's view of the module.
//
// The site, version, trash, certificate and backup capabilities. The agent's own
// site.read/apply/delete are not exposed here - they take a rendered config,
// and a model that can hand nginx an arbitrary file is a model that can take
// the panel's sites down. The panel renders; the assistant chooses.

import (
	"context"
	"encoding/json"

	sitemodel "saopanel/internal/site"
	"saopanel/pkg/tool"
)

func (m *Module) Tools() []tool.Tool {
	return []tool.Tool{
		m.listTool(), m.getTool(), m.previewTool(), m.versionsTool(),
		m.applyTool(), m.createTool(), m.updateTool(), m.deleteTool(),
		m.restoreTool(), m.trashListTool(), m.trashRestoreTool(),
		m.sslStatusTool(), m.sslIssueTool(), m.sslRenewTool(), m.sslSettingsTool(),
		m.backupCreateTool(), m.backupListTool(), m.backupRestoreTool(),
		m.conflictsTool(), m.nginxTestTool(), m.logsTopTool(), m.reloadTool(),
	}
}

const siteSchema = `{"type":"object","required":["id","domains"],"properties":{
	"id":{"type":"string","description":"1-32 lowercase letters, digits or hyphens"},
	"name":{"type":"string"},
	"domains":{"type":"array","items":{"type":"string"},"description":"at most 16 hostnames"},
	"root":{"type":"string","description":"defaults to <web root>/<id>"},
	"runtime":{"type":"string","enum":["static","php","proxy"]},
	"php_version":{"type":"string","description":"required for a php site, for example 8.3"},
	"upstream":{"type":"string","description":"required for a proxy site: host:port or unix:/path"}}}`

const siteIDSchema = `{"type":"object","required":["id"],"properties":{"id":{"type":"string"}}}`

const siteVersionSchema = `{"type":"object","required":["id"],"properties":{
	"id":{"type":"string"},
	"version":{"type":"integer","description":"read one version; omitted lists the history"}}}`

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

func (m *Module) getTool() tool.Tool {
	return tool.Tool{
		Name: "site.get", Title: "读取站点", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "读取一个站点及其当前版本",
		Schema: json.RawMessage(siteIDSchema),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			return m.Get(ctx, in.ID)
		},
	}
}

func (m *Module) previewTool() tool.Tool {
	return tool.Tool{
		Name: "site.preview", Title: "预览站点配置", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "渲染站点配置，不落盘",
		Schema: json.RawMessage(siteSchema),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in sitemodel.Site
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			conf, err := m.Preview(ctx, in.ID, in)
			if err != nil {
				return nil, err
			}
			return map[string]any{"conf": conf}, nil
		},
	}
}

func (m *Module) versionsTool() tool.Tool {
	return tool.Tool{
		Name: "site.versions", Title: "站点版本", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "读取版本列表或一个版本",
		Schema: json.RawMessage(siteVersionSchema),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID      string `json:"id"`
				Version int    `json:"version"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			if in.Version > 0 {
				return m.Version(ctx, in.ID, in.Version)
			}
			return m.Versions(ctx, in.ID)
		},
	}
}

func (m *Module) applyTool() tool.Tool {
	return tool.Tool{
		Name: "site.apply", Title: "新建或修改站点", Risk: tool.RiskWrite, Idempotent: false,
		Desc:   "新建或修改一个站点：渲染 site-conf、nginx -t 校验、reload；失败自动回滚",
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

func (m *Module) createTool() tool.Tool {
	return tool.Tool{
		Name: "site.create", Title: "创建站点", Risk: tool.RiskWrite, Idempotent: false,
		Desc:   "创建站点；id 已存在时拒绝",
		Schema: json.RawMessage(siteSchema),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in sitemodel.Site
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			exists, err := m.siteExists(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			if exists {
				return nil, coded(CodeSiteExists, "site already exists: "+in.ID)
			}
			v, warnings, err := m.saveAs(ctx, in, "ai", "site.create")
			if err != nil {
				return nil, err
			}
			return map[string]any{"site": v, "warnings": warnings}, nil
		},
	}
}

func (m *Module) updateTool() tool.Tool {
	return tool.Tool{
		Name: "site.update", Title: "修改站点", Risk: tool.RiskWrite, Idempotent: false,
		Desc:   "修改站点；id 不存在时拒绝",
		Schema: json.RawMessage(siteSchema),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in sitemodel.Site
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			exists, err := m.siteExists(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			if !exists {
				return nil, coded(CodeSiteNotFound, "site not found: "+in.ID)
			}
			v, warnings, err := m.saveAs(ctx, in, "ai", "site.update")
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
		Desc: "移入回收站；confirm 必须等于 id，网站目录保留",
		Schema: json.RawMessage(`{"type":"object","required":["id","confirm"],"properties":{
			"id":{"type":"string"},"confirm":{"type":"string"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				ID      string `json:"id"`
				Confirm string `json:"confirm"`
			}
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			if a.Confirm != a.ID {
				return nil, coded(CodeConfirmRequired, "confirm must equal the site id")
			}
			if err := m.Delete(ctx, a.ID); err != nil {
				return nil, err
			}
			return map[string]any{"deleted": a.ID}, nil
		},
	}
}

func (m *Module) restoreTool() tool.Tool {
	return tool.Tool{
		Name: "site.restore", Title: "恢复版本", Risk: tool.RiskWrite, Idempotent: false,
		Desc: "把站点恢复到指定版本，生成新版本",
		Schema: json.RawMessage(`{"type":"object","required":["id","version"],"properties":{
			"id":{"type":"string"},"version":{"type":"integer"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID      string `json:"id"`
				Version int    `json:"version"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			res, err := m.RestoreVersion(ctx, in.ID, in.Version, "ai", "site.restore")
			if err != nil {
				return nil, err
			}
			return map[string]any{"site": res.Site, "versions": res.Versions}, nil
		},
	}
}

func (m *Module) trashListTool() tool.Tool {
	return tool.Tool{
		Name: "site.trash.list", Title: "回收站列表", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "列出回收站条目",
		Schema: json.RawMessage(`{"type":"object","properties":{}}`),
		Call: func(ctx context.Context, _ json.RawMessage) (any, error) {
			return m.Trash(ctx)
		},
	}
}

func (m *Module) trashRestoreTool() tool.Tool {
	return tool.Tool{
		Name: "site.trash.restore", Title: "从回收站恢复", Risk: tool.RiskWrite, Idempotent: false,
		Desc:   "从回收站恢复站点",
		Schema: json.RawMessage(siteIDSchema),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			return m.RestoreTrash(ctx, in.ID, "ai", "site.trash.restore")
		},
	}
}
