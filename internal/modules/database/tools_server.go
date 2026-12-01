package database

// Server-first database tools. The older source-based tools remain for
// explicitly adopted read-only databases; these tools operate on the managed
// server + database + account model and reuse the same HTTP-path methods.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"saopanel/pkg/tool"
)

func (m *Module) serverTools() []tool.Tool {
	return []tool.Tool{
		m.serversReadTool(), m.serverDatabasesReadTool(),
		m.serverUsersReadTool(), m.serverBackupsReadTool(),
		m.createDatabaseTool(), m.dropDatabaseTool(),
		m.userGrantTool(false), m.userGrantTool(true), m.userPasswordTool(),
		m.serverAdoptTool(), m.serverUserCreateTool(), m.serverUserDeleteTool(),
		m.statsTool(),
		m.importDatabaseTool(), m.exportDatabaseTool(),
		m.serverBackupTool(), m.serverRestoreTool(),
	}
}

func (m *Module) serversReadTool() tool.Tool {
	return tool.Tool{
		Name: "database.servers", Title: "数据库服务器列表",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 15 * time.Second,
		Desc:   "列出已纳管的 MariaDB/PostgreSQL 服务器；会先做本机发现",
		Schema: json.RawMessage(`{"type":"object","properties":{}}`),
		Validate: func(raw json.RawMessage) error {
			var in struct{}
			return decodeToolArgs(raw, &in)
		},
		Call: func(ctx context.Context, _ json.RawMessage) (any, error) {
			return m.ListServers(ctx)
		},
	}
}

func (m *Module) serverDatabasesReadTool() tool.Tool {
	return tool.Tool{
		Name: "database.server_databases", Title: "服务器数据库列表",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 30 * time.Second,
		Desc: "列出某台服务器上的数据库；服务器不可达时返回缓存目录并标记 stale",
		Schema: json.RawMessage(`{"type":"object","required":["server_id"],
			"properties":{"server_id":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error { return validateServerID(raw) },
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in serverIDArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return nil, err
			}
			return m.ServerDatabases(ctx, in.ServerID)
		},
	}
}

func (m *Module) serverUsersReadTool() tool.Tool {
	return tool.Tool{
		Name: "database.server_users", Title: "服务器账号列表",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 30 * time.Second,
		Schema: json.RawMessage(`{"type":"object","required":["server_id"],
			"properties":{"server_id":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error { return validateServerID(raw) },
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in serverIDArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return nil, err
			}
			return m.ListServerUsers(ctx, in.ServerID)
		},
	}
}

func (m *Module) serverBackupsReadTool() tool.Tool {
	return tool.Tool{
		Name: "database.server_backups", Title: "服务器数据库备份列表",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 15 * time.Second,
		Schema: json.RawMessage(`{"type":"object","required":["server_id","database"],
			"properties":{"server_id":{"type":"string"},"database":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error {
			var in serverDatabaseArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return err
			}
			return requireServerDatabaseArgs(in)
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in serverDatabaseArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return nil, err
			}
			return m.ListServerBackups(ctx, in.ServerID, in.Database)
		},
	}
}

func (m *Module) createDatabaseTool() tool.Tool {
	return tool.Tool{
		Name: "database.create", Title: "创建数据库",
		Risk: tool.RiskWrite, Idempotent: false, Timeout: 30 * time.Second,
		Desc: "在已纳管服务器上建库；拒绝系统库，字符集只接受 utf8mb4/UTF8",
		Schema: json.RawMessage(`{"type":"object","required":["server_id","name"],
			"properties":{"server_id":{"type":"string"},"name":{"type":"string"},
			"charset":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error {
			var in createDatabaseArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return err
			}
			if strings.TrimSpace(in.ServerID) == "" || strings.TrimSpace(in.Name) == "" {
				return errors.New("server_id and name are required")
			}
			return nil
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in createDatabaseArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return nil, err
			}
			return m.CreateServerDatabase(ctx, in.ServerID, CreateServerDatabaseInput{
				Name: in.Name, Charset: in.Charset, Confirm: in.Name,
			})
		},
	}
}

func (m *Module) dropDatabaseTool() tool.Tool {
	return tool.Tool{
		Name: "database.drop", Title: "删除数据库",
		Risk: tool.RiskDestructive, Idempotent: false, Timeout: 31 * time.Minute,
		Desc: "先做安全备份再 DROP；confirm 必须等于库名，拒绝系统库",
		Schema: json.RawMessage(`{"type":"object","required":["server_id","name","confirm"],
			"properties":{"server_id":{"type":"string"},"name":{"type":"string"},
			"confirm":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error {
			var in dropDatabaseArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return err
			}
			if strings.TrimSpace(in.ServerID) == "" || strings.TrimSpace(in.Name) == "" ||
				strings.TrimSpace(in.Confirm) == "" {
				return errors.New("server_id, name and confirm are required")
			}
			return nil
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in dropDatabaseArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return nil, err
			}
			if err := m.DeleteServerDatabase(ctx, in.ServerID, in.Name, in.Confirm); err != nil {
				return nil, err
			}
			return map[string]any{"deleted": in.Name}, nil
		},
	}
}

func (m *Module) userGrantTool(revoke bool) tool.Tool {
	name, title := "database.user_grant", "授予数据库权限"
	risk := tool.RiskWrite
	if revoke {
		name, title, risk = "database.user_revoke", "回收数据库权限", tool.RiskDestructive
	}
	schema := `{"type":"object","required":["server_id","user","database","privileges"],
		"properties":{"server_id":{"type":"string"},"user":{"type":"string"},
		"host":{"type":"string"},"database":{"type":"string"},"schema":{"type":"string"},
		"table":{"type":"string"},"privileges":{"type":"array","items":{"type":"string"}},
		"confirm":{"type":"string"}}}`
	if !revoke {
		schema = strings.Replace(schema, `,"confirm":{"type":"string"}`, "", 1)
	}
	return tool.Tool{
		Name: name, Title: title, Risk: risk, Idempotent: true, Timeout: 30 * time.Second,
		Desc:   "库级授权；MySQL 用 database.*，PostgreSQL 可指定 schema/table",
		Schema: json.RawMessage(schema),
		Validate: func(raw json.RawMessage) error {
			var in databaseGrantArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return err
			}
			if strings.TrimSpace(in.ServerID) == "" || strings.TrimSpace(in.User) == "" ||
				strings.TrimSpace(in.Database) == "" || len(in.Privileges) == 0 {
				return errors.New("server_id, user, database and privileges are required")
			}
			if revoke && strings.TrimSpace(in.Confirm) == "" {
				return errors.New("confirm is required for a revoke")
			}
			return nil
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in databaseGrantArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return nil, err
			}
			input := ServerGrantInput{
				Host: in.Host, Database: in.Database, Schema: in.Schema,
				Table: in.Table, Privileges: in.Privileges, Confirm: in.Confirm,
			}
			if revoke {
				return map[string]any{"revoked": true},
					m.RevokeServerUser(ctx, in.ServerID, in.User, input)
			}
			return map[string]any{"granted": true},
				m.GrantServerUser(ctx, in.ServerID, in.User, input)
		},
	}
}

func (m *Module) userPasswordTool() tool.Tool {
	return tool.Tool{
		Name: "database.user_password", Title: "修改数据库账号密码",
		Risk: tool.RiskWrite, Idempotent: false, Timeout: 30 * time.Second,
		Desc: "写入新密码；confirm 必须等于用户名，结果与审计都不会复述密码",
		Schema: json.RawMessage(`{"type":"object","required":["server_id","user","password","confirm"],
			"properties":{"server_id":{"type":"string"},"user":{"type":"string"},
			"host":{"type":"string"},"password":{"type":"string"},"confirm":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error {
			var in databasePasswordArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return err
			}
			if strings.TrimSpace(in.ServerID) == "" || strings.TrimSpace(in.User) == "" ||
				in.Password == "" || strings.TrimSpace(in.Confirm) == "" {
				return errors.New("server_id, user, password and confirm are required")
			}
			return nil
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in databasePasswordArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return nil, err
			}
			err := m.SetServerUserPassword(ctx, in.ServerID, in.User, in.Host,
				in.Password, in.Confirm)
			if err != nil {
				return nil, err
			}
			return map[string]any{"updated": in.User}, nil
		},
	}
}

func (m *Module) importDatabaseTool() tool.Tool {
	return tool.Tool{
		Name: "database.import", Title: "导入 SQL 到数据库",
		Risk: tool.RiskWrite, Idempotent: false, Timeout: 5 * time.Minute,
		Desc: "从允许目录的 .sql 文件提交导入 job；文件最大 512 MiB，失败自动回滚",
		Schema: json.RawMessage(`{"type":"object","required":["server_id","database","path"],
			"properties":{"server_id":{"type":"string"},"database":{"type":"string"},
			"path":{"type":"string"}}}`),
		PathParams: []string{"path"},
		Validate:   func(raw json.RawMessage) error { return validateFileJobArgs(raw) },
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in databaseFileJobArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return nil, err
			}
			job, err := m.ImportServerDatabase(ctx, in.ServerID, in.Database, in.Path)
			if err != nil {
				return nil, err
			}
			return map[string]any{"job": job, "database": in.Database}, nil
		},
	}
}

func (m *Module) exportDatabaseTool() tool.Tool {
	return tool.Tool{
		Name: "database.export", Title: "导出数据库 SQL",
		Risk: tool.RiskWrite, Idempotent: false, Timeout: 30 * time.Second,
		Desc: "提交导出 job 到允许目录；目标文件必须不存在，不会覆盖已有文件",
		Schema: json.RawMessage(`{"type":"object","required":["server_id","database","path"],
			"properties":{"server_id":{"type":"string"},"database":{"type":"string"},
			"path":{"type":"string"}}}`),
		PathParams: []string{"path"},
		Validate:   func(raw json.RawMessage) error { return validateFileJobArgs(raw) },
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in databaseFileJobArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return nil, err
			}
			job, err := m.ExportServerDatabase(ctx, in.ServerID, in.Database, in.Path)
			if err != nil {
				return nil, err
			}
			return map[string]any{"job": job, "path": in.Path}, nil
		},
	}
}

func (m *Module) serverBackupTool() tool.Tool {
	return tool.Tool{
		Name: "database.server_backup", Title: "备份服务器数据库",
		Risk: tool.RiskWrite, Idempotent: false, Timeout: 30 * time.Second,
		Desc: "提交逻辑备份 job；返回 job 与备份目录行",
		Schema: json.RawMessage(`{"type":"object","required":["server_id","database"],
			"properties":{"server_id":{"type":"string"},"database":{"type":"string"},
			"name":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error {
			var in serverBackupArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return err
			}
			return requireServerDatabaseArgs(serverDatabaseArgs{
				ServerID: in.ServerID, Database: in.Database,
			})
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in serverBackupArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return nil, err
			}
			job, entry, err := m.CreateServerBackup(ctx, in.ServerID, in.Database,
				CreateServerBackupInput{Name: in.Name})
			if err != nil {
				return nil, err
			}
			return map[string]any{"job": job, "backup": entry}, nil
		},
	}
}

func (m *Module) serverRestoreTool() tool.Tool {
	return tool.Tool{
		Name: "database.server_restore", Title: "恢复服务器数据库备份",
		Risk: tool.RiskDestructive, Idempotent: false, Timeout: 30 * time.Second,
		Desc: "从已有逻辑备份恢复；confirm 必须等于库名，job 会先做安全备份",
		Schema: json.RawMessage(`{"type":"object","required":["server_id","database","backup","confirm"],
			"properties":{"server_id":{"type":"string"},"database":{"type":"string"},
			"backup":{"type":"string"},"confirm":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error {
			var in serverRestoreArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return err
			}
			if strings.TrimSpace(in.ServerID) == "" || strings.TrimSpace(in.Database) == "" ||
				strings.TrimSpace(in.Backup) == "" || strings.TrimSpace(in.Confirm) == "" {
				return errors.New("server_id, database, backup and confirm are required")
			}
			return nil
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in serverRestoreArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return nil, err
			}
			job, err := m.RestoreServerBackup(ctx, in.ServerID, in.Database,
				in.Backup, in.Confirm)
			if err != nil {
				return nil, err
			}
			return map[string]any{"job": job}, nil
		},
	}
}
