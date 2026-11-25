package database

import (
	"context"
	"encoding/json"
	"time"

	"saopanel/pkg/tool"
)

const idSchema = `{"type":"object","required":["id"],"properties":{"id":{"type":"string"}}}`

func (m *Module) Tools() []tool.Tool {
	return []tool.Tool{
		m.registerTool(), m.listTool(), m.unregisterTool(), m.schemaTool(),
		m.previewTool(), m.queryTool(), m.setQueryEnabledTool(), m.managementStatusTool(),
		m.backupListTool(), m.backupCreateTool(), m.usersTool(), m.grantsTool(), m.catalogTool(),
	}
}

func (m *Module) usersTool() tool.Tool {
	return tool.Tool{
		Name: "database.users", Title: "列出数据库用户",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 15 * time.Second,
		Desc:   "列出 MySQL/Postgres 账号；SQLite 返回 management_unsupported",
		Schema: json.RawMessage(idSchema),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			return m.ListUsers(ctx, in.ID)
		},
	}
}

func (m *Module) grantsTool() tool.Tool {
	return tool.Tool{
		Name: "database.grants", Title: "列出账号授权",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 15 * time.Second,
		Schema: json.RawMessage(`{"type":"object","required":["id","user"],
			"properties":{"id":{"type":"string"},"user":{"type":"string"},"host":{"type":"string"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID   string `json:"id"`
				User string `json:"user"`
				Host string `json:"host"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			return m.UserGrants(ctx, in.ID, in.User, in.Host)
		},
	}
}

func (m *Module) catalogTool() tool.Tool {
	return tool.Tool{
		Name: "database.catalog", Title: "列出数据库",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 15 * time.Second,
		Schema: json.RawMessage(idSchema),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			return m.ListCatalog(ctx, in.ID)
		},
	}
}

func (m *Module) backupListTool() tool.Tool {
	return tool.Tool{
		Name: "database.backup_list", Title: "列出数据库备份",
		Risk: tool.RiskRead, Idempotent: true,
		Schema: json.RawMessage(idSchema),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			return m.ListBackups(ctx, in.ID)
		},
	}
}

func (m *Module) backupCreateTool() tool.Tool {
	return tool.Tool{
		Name: "database.backup_create", Title: "创建数据库备份",
		Risk: tool.RiskRead, Idempotent: false, Timeout: 10 * time.Second,
		Desc: "提交后台 dump 任务；不包含导入或恢复",
		Schema: json.RawMessage(`{"type":"object","required":["id"],"properties":{
			"id":{"type":"string"},"kind":{"type":"string"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID   string `json:"id"`
				Kind string `json:"kind"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			return m.CreateBackup(ctx, in.ID, in.Kind)
		},
	}
}

func (m *Module) registerTool() tool.Tool {
	return tool.Tool{
		Name: "database.register", Title: "注册只读数据库",
		Risk: tool.RiskRead, Idempotent: false,
		Desc: "注册 SQLite、MySQL 或 Postgres 只读目标；远程 DSN 只在本次调用出现",
		Schema: json.RawMessage(`{"type":"object","required":["id"],"properties":{
			"id":{"type":"string"},"engine":{"type":"string"},"display_name":{"type":"string"},
			"sqlite_path":{"type":"string"},"dsn":{"type":"string"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in RegisterInput
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			return m.RegisterSource(ctx, in)
		},
	}
}

func (m *Module) listTool() tool.Tool {
	return tool.Tool{
		Name: "database.list", Title: "列出已注册数据库",
		Risk: tool.RiskRead, Idempotent: true,
		Desc:   "列出只读数据库注册表，不返回任何 secret",
		Schema: json.RawMessage(`{"type":"object","properties":{}}`),
		Call: func(ctx context.Context, _ json.RawMessage) (any, error) {
			return m.List(ctx)
		},
	}
}

func (m *Module) unregisterTool() tool.Tool {
	return tool.Tool{
		Name: "database.unregister", Title: "注销数据库",
		Risk: tool.RiskRead, Idempotent: false,
		Desc:   "只删除面板注册行，不删除、不修改目标数据库",
		Schema: json.RawMessage(idSchema),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			return map[string]any{"deleted": in.ID}, m.Unregister(ctx, in.ID)
		},
	}
}

func (m *Module) schemaTool() tool.Tool {
	return tool.Tool{
		Name: "database.schema", Title: "读取数据库 schema",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 15 * time.Second,
		Desc:   "读取表、列、索引和行数估计；不需要开启查询",
		Schema: json.RawMessage(idSchema),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			return m.Schema(ctx, in.ID)
		},
	}
}

func (m *Module) previewTool() tool.Tool {
	return tool.Tool{
		Name: "database.preview", Title: "预览表数据",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 10 * time.Second,
		Desc: "返回最多 20 行、16 KiB 的脱敏预览；query_enabled 必须开启",
		Schema: json.RawMessage(`{"type":"object","required":["id","table"],"properties":{
			"id":{"type":"string"},"table":{"type":"string"},"limit":{"type":"integer"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID    string `json:"id"`
				Table string `json:"table"`
				Limit int    `json:"limit"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			return m.Preview(ctx, in.ID, PreviewInput{Table: in.Table, Limit: in.Limit})
		},
	}
}

func (m *Module) queryTool() tool.Tool {
	return tool.Tool{
		Name: "database.query", Title: "只读查询",
		Risk: tool.RiskRead, Idempotent: false, Timeout: 10 * time.Second,
		Desc: "执行一条 SELECT/WITH；200 行、256 KiB、5 秒上限；query_enabled 必须开启",
		Schema: json.RawMessage(`{"type":"object","required":["id","sql"],"properties":{
			"id":{"type":"string"},"sql":{"type":"string"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID  string `json:"id"`
				SQL string `json:"sql"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			return m.Query(ctx, in.ID, in.SQL)
		},
	}
}

func (m *Module) setQueryEnabledTool() tool.Tool {
	return tool.Tool{
		Name: "database.set_query_enabled", Title: "开关数据库查询",
		Risk: tool.RiskRead, Idempotent: true,
		Desc: "开启或关闭 preview/query；注册和 schema 不受影响",
		Schema: json.RawMessage(`{"type":"object","required":["id","enabled"],"properties":{
			"id":{"type":"string"},"enabled":{"type":"boolean"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID      string `json:"id"`
				Enabled bool   `json:"enabled"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			return m.SetQueryEnabled(ctx, in.ID, in.Enabled)
		},
	}
}

func (m *Module) managementStatusTool() tool.Tool {
	return tool.Tool{
		Name: "database.management_status", Title: "数据库管理状态",
		Risk: tool.RiskRead, Idempotent: true,
		Desc:   "查看管理门是否开启；不返回管理 DSN",
		Schema: json.RawMessage(idSchema),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			return m.Management(ctx, in.ID)
		},
	}
}
