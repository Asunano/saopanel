package database

import (
	"context"
	"encoding/json"
	"time"

	"saopanel/internal/core/approval"
	"saopanel/pkg/tool"
)

const idSchema = `{"type":"object","required":["id"],"properties":{"id":{"type":"string"}}}`

func (m *Module) Tools() []tool.Tool {
	items := []tool.Tool{
		m.registerTool(), m.listTool(), m.unregisterTool(), m.schemaTool(),
		m.previewTool(), m.queryTool(), m.setQueryEnabledTool(), m.managementStatusTool(),
		m.backupListTool(), m.backupCreateTool(), m.usersTool(), m.grantsTool(), m.catalogTool(),
		m.userCreateTool(), m.userDropTool(),
	}
	items = append(items, m.serverTools()...)
	for i := range items {
		items[i] = guardDatabaseTool(items[i])
	}
	return items
}

// guardDatabaseTool makes the AI loop's empty role equivalent to the panel's
// administrator while still refusing an explicit non-admin role. The HTTP
// layer sets the real role on every authenticated request, so this wrapper
// cannot turn an unauthenticated request into an admin one.
func guardDatabaseTool(t tool.Tool) tool.Tool {
	call := t.Call
	if call == nil {
		return t
	}
	t.Call = func(ctx context.Context, raw json.RawMessage) (any, error) {
		ctx, err := databaseToolContext(ctx)
		if err != nil {
			return nil, err
		}
		return call(ctx, raw)
	}
	return t
}

func databaseToolContext(ctx context.Context) (context.Context, error) {
	switch approval.RoleFrom(ctx) {
	case "", "admin":
		return approval.WithRole(ctx, "admin"), nil
	default:
		return ctx, coded(CodeAdminRequired, "administrator role required")
	}
}

// userCreateTool is a write: it hands out a login. The password travels in the
// call, never in the approved payload, and invoke's risk gate - not a nonce in
// the arguments - is what a human approves.
func (m *Module) userCreateTool() tool.Tool {
	return tool.Tool{
		Name: "database.user_create", Title: "创建数据库账号",
		Risk: tool.RiskWrite, Idempotent: false, Timeout: 15 * time.Second,
		Desc: "在已启用管理的源上建号；重名返回 database_user_exists",
		Schema: json.RawMessage(`{"type":"object","required":["id","user","password"],
			"properties":{"id":{"type":"string"},"user":{"type":"string"},"host":{"type":"string"},
			"password":{"type":"string"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID       string `json:"id"`
				User     string `json:"user"`
				Host     string `json:"host"`
				Password string `json:"password"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			account := AccountInput{User: in.User, Host: in.Host, Password: in.Password}
			src, err := m.prepareAccount(ctx, in.ID, in.User, in.Host)
			if err != nil {
				return nil, err
			}
			return m.createAccountOn(ctx, src, account)
		},
	}
}

// userDropTool is destructive: the caller types the account name, and invoke
// asks a human before the call arrives.
func (m *Module) userDropTool() tool.Tool {
	return tool.Tool{
		Name: "database.user_drop", Title: "删除数据库账号",
		Risk: tool.RiskDestructive, Idempotent: false, Timeout: 15 * time.Second,
		Desc: "删除账号；拒绝 root 等系统账号",
		Schema: json.RawMessage(`{"type":"object","required":["id","user","confirm"],
			"properties":{"id":{"type":"string"},"user":{"type":"string"},"host":{"type":"string"},
			"confirm":{"type":"string"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID      string `json:"id"`
				User    string `json:"user"`
				Host    string `json:"host"`
				Confirm string `json:"confirm"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			drop := DropInput{User: in.User, Host: in.Host, Confirm: in.Confirm}
			src, err := m.prepareAccount(ctx, in.ID, in.User, in.Host)
			if err != nil {
				return nil, err
			}
			if err := dropConfirm(drop); err != nil {
				return nil, err
			}
			return m.dropAccountOn(ctx, src, drop)
		},
	}
}

func (m *Module) usersTool() tool.Tool {
	return tool.Tool{
		Name: "database.users", Title: "列出数据库用户",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 15 * time.Second,
		Desc:   "列出 MySQL/Postgres 账号；SQLite 不支持",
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
		Desc:   "移入回收站，30 天内可恢复；不改目标库",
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
		Desc: "执行 SELECT/WITH；200 行、256 KiB、5 秒；需开启 query",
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
