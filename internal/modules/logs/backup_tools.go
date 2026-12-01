package logs

// Unified backup.* namespace. The panel has three backup stores today
// (self-backup, site archives, database dumps) behind three different tools;
// this provider gives the assistant one stable vocabulary without adding a
// seventeenth menu module. Every write delegates to the owning module's Call,
// so validation, allowlists and business logic stay in one place.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"saopanel/internal/auth"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/core/registry"
	"saopanel/internal/selfbackup"
	"saopanel/pkg/tool"
)

// backupProvider is a tool namespace, not a module: it has no menu, no HTTP
// surface and does not change the module count.
const backupProvider = "backup"

var backupListKinds = map[string]struct{}{
	"panel":    {},
	"site":     {},
	"database": {},
}

// backupErr carries a stable code through the invoke envelope.
type backupErr struct {
	code string
	msg  string
}

func (e *backupErr) Error() string { return e.msg }
func (e *backupErr) Code() string  { return e.code }

func backupCoded(code, msg string) error { return &backupErr{code: code, msg: msg} }

func (m *Module) backupTools() []tool.Tool {
	return []tool.Tool{
		m.backupSiteTool(), m.backupDatabaseTool(),
		m.backupPanelTool(), m.backupListTool(),
	}
}

func (m *Module) backupSiteTool() tool.Tool {
	return tool.Tool{
		Name: "backup.site", Title: "备份站点", Risk: tool.RiskWrite,
		Timeout: 31 * time.Minute,
		Desc:    "备份站点配置、文件与可选数据库；委托 site.backup_create，参数与结果原样透传",
		Schema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["id"],
			"properties":{"id":{"type":"string"},"include_db":{"type":"boolean"}}}`),
		Validate: validateBackupSiteArgs,
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := backupAdminGate(ctx); err != nil {
				return nil, err
			}
			if err := validateBackupSiteArgs(raw); err != nil {
				return nil, err
			}
			return m.backupDelegate(ctx, "site.backup_create", raw)
		},
	}
}

func (m *Module) backupDatabaseTool() tool.Tool {
	return tool.Tool{
		Name: "backup.database", Title: "备份数据库", Risk: tool.RiskWrite,
		Timeout: time.Minute,
		Desc:    "对纳管服务器上的数据库提交逻辑备份；委托 database.server_backup",
		Schema: json.RawMessage(`{"type":"object","additionalProperties":false,
			"required":["server_id","database"],"properties":{
			"server_id":{"type":"string"},"database":{"type":"string"}}}`),
		Validate: validateBackupDatabaseArgs,
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := backupAdminGate(ctx); err != nil {
				return nil, err
			}
			if err := validateBackupDatabaseArgs(raw); err != nil {
				return nil, err
			}
			return m.backupDelegate(ctx, "database.server_backup", raw)
		},
	}
}

func (m *Module) backupPanelTool() tool.Tool {
	return tool.Tool{
		Name: "backup.panel", Title: "备份面板", Risk: tool.RiskWrite,
		Timeout: 10 * time.Minute,
		Desc:    "创建一份面板 SQLite 自备份；正在运行时返回 backup_busy",
		Schema:  json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{}}`),
		Validate: func(raw json.RawMessage) error {
			var in struct{}
			return decodeBackupArgs(raw, &in)
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := backupAdminGate(ctx); err != nil {
				return nil, err
			}
			if err := decodeBackupArgs(raw, &struct{}{}); err != nil {
				return nil, err
			}
			svc := m.backupService()
			if svc == nil {
				return nil, backupCoded("backup_unavailable", "panel backup is not configured")
			}
			b, err := svc.Run(ctx)
			if err != nil {
				if errors.Is(err, selfbackup.ErrBusy) {
					return nil, backupCoded("backup_busy", "a panel backup is already running")
				}
				return nil, backupCoded("backup_failed", err.Error())
			}
			audit.Emit(ctx, audit.Event{
				Actor: approval.ActorFrom(ctx), Event: "panel.backup_requested", Module: Name,
				Path: b.Path, SHA256: b.SHA256,
				Extra: map[string]any{"bytes": b.Size, "tool": "backup.panel"},
			})
			return map[string]any{
				"name": b.Name, "size": b.Size, "created_at": b.CreatedAt,
				"sha256": b.SHA256, "schema": b.Schema,
			}, nil
		},
	}
}

func (m *Module) backupListTool() tool.Tool {
	return tool.Tool{
		Name: "backup.list", Title: "备份列表", Risk: tool.RiskRead,
		Idempotent: true, Timeout: time.Minute,
		Desc: "列出面板/站点/数据库备份；kind 省略时默认 panel",
		Schema: json.RawMessage(`{"type":"object","additionalProperties":false,
			"properties":{"kind":{"type":"string","enum":["panel","site","database"]},
			"id":{"type":"string"},"server_id":{"type":"string"},"database":{"type":"string"}}}`),
		Validate: validateBackupListArgs,
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := validateBackupListArgs(raw); err != nil {
				return nil, err
			}
			var in backupListArgs
			if err := decodeBackupArgs(raw, &in); err != nil {
				return nil, err
			}
			return m.listBackups(ctx, in)
		},
	}
}

type backupListArgs struct {
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	ServerID string `json:"server_id"`
	Database string `json:"database"`
}

type backupDatabaseArgs struct {
	ServerID string `json:"server_id"`
	Database string `json:"database"`
}

// backupListResult is the one shape all three kinds return. Source names the
// store so a caller can tell "panel" apart from a delegated module result.
type backupListResult struct {
	Kind   string `json:"kind"`
	Source string `json:"source"`
	Items  any    `json:"items"`
	Count  int    `json:"count"`
}

func (m *Module) listBackups(ctx context.Context, in backupListArgs) (backupListResult, error) {
	switch in.Kind {
	case "", "panel":
		return m.listPanelBackups()
	case "site":
		return m.listSiteBackups(ctx, in.ID)
	case "database":
		return m.listDatabaseBackups(ctx, in)
	default:
		return backupListResult{}, backupCoded("args_invalid", "kind must be panel, site or database")
	}
}

func (m *Module) listPanelBackups() (backupListResult, error) {
	svc := m.backupService()
	if svc == nil {
		return backupListResult{}, backupCoded("backup_unavailable", "panel backup is not configured")
	}
	snapshots, err := svc.List()
	if err != nil {
		return backupListResult{}, backupCoded("backup_failed", err.Error())
	}
	items := make([]panelBackupView, 0, len(snapshots))
	for _, b := range snapshots {
		items = append(items, panelBackupView{
			Name: b.Name, Size: b.Size, CreatedAt: b.CreatedAt,
			SHA256: b.SHA256, Schema: b.Schema, Version: b.Version,
			Integrity: b.Integrity,
		})
	}
	return backupListResult{Kind: "panel", Source: "selfbackup", Items: items, Count: len(items)}, nil
}

// panelBackupView drops the absolute path and the auth-key hash: a read tool
// may be called by a non-admin, and neither is needed to show the snapshot.
type panelBackupView struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"created_at"`
	SHA256    string    `json:"sha256,omitempty"`
	Schema    string    `json:"schema,omitempty"`
	Version   string    `json:"version,omitempty"`
	Integrity string    `json:"integrity,omitempty"`
}

func (m *Module) listSiteBackups(ctx context.Context, id string) (backupListResult, error) {
	args := json.RawMessage(`{}`)
	if id != "" {
		raw, err := json.Marshal(map[string]string{"id": id})
		if err != nil {
			return backupListResult{}, backupCoded("internal", err.Error())
		}
		args = raw
	}
	data, err := m.backupDelegate(ctx, "site.backup_list", args)
	if err != nil {
		return backupListResult{}, err
	}
	items, err := backupItems(data)
	if err != nil {
		return backupListResult{}, err
	}
	return backupListResult{Kind: "site", Source: "site", Items: items, Count: len(items)}, nil
}

func (m *Module) listDatabaseBackups(ctx context.Context, in backupListArgs) (backupListResult, error) {
	args, err := json.Marshal(map[string]string{
		"server_id": in.ServerID, "database": in.Database,
	})
	if err != nil {
		return backupListResult{}, backupCoded("internal", err.Error())
	}
	data, err := m.backupDelegate(ctx, "database.server_backups", args)
	if err != nil {
		return backupListResult{}, err
	}
	items, err := backupItems(data)
	if err != nil {
		return backupListResult{}, err
	}
	return backupListResult{Kind: "database", Source: "database", Items: items, Count: len(items)}, nil
}

// backupItems normalises "backups" (site/database) and "items" into one list.
func backupItems(data any) ([]json.RawMessage, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, backupCoded("internal", err.Error())
	}
	var env struct {
		Items   []json.RawMessage `json:"items"`
		Backups []json.RawMessage `json:"backups"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, backupCoded("internal", "cannot read the delegated backup list")
	}
	items := env.Items
	if items == nil {
		items = env.Backups
	}
	if items == nil {
		items = []json.RawMessage{}
	}
	return items, nil
}

// backupDelegate resolves the owning tool at call time and invokes its Call
// with the same context (approval id, actor, role). A missing tool is a soft
// runtime condition, not a startup dependency on module registration order.
func (m *Module) backupDelegate(ctx context.Context, name string, args json.RawMessage) (any, error) {
	reg := m.registryRef()
	if reg == nil {
		return nil, backupCoded("backup_tool_unavailable", "tool registry is not available")
	}
	owner, t, ok := reg.FindTool(name)
	if !ok || t.Call == nil {
		return nil, backupCoded("backup_tool_unavailable", "tool "+name+" is unavailable")
	}
	if reg.IsDisabled(owner) {
		return nil, backupCoded("backup_tool_unavailable", "module "+owner+" is disabled")
	}
	if t.Validate != nil {
		if err := t.Validate(args); err != nil {
			var coded interface{ Code() string }
			if errors.As(err, &coded) {
				return nil, err
			}
			return nil, backupCoded("args_invalid", err.Error())
		}
	}
	return t.Call(ctx, args)
}

func (m *Module) registryRef() *registry.Registry {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.reg
}

// backupAdminGate keeps explicit non-admin principals out of the write tools.
// The empty role is the trusted in-process AI/subpanel principal; browser
// sessions must be admin, matching the rest of the logs module.
func backupAdminGate(ctx context.Context) error {
	role := approval.RoleFrom(ctx)
	if role == "" || role == auth.RoleAdmin {
		return nil
	}
	return backupCoded("backup_admin_required", "administrator role required")
}

func validateBackupSiteArgs(raw json.RawMessage) error {
	var in struct {
		ID        string `json:"id"`
		IncludeDB bool   `json:"include_db"`
	}
	if err := decodeBackupArgs(raw, &in); err != nil {
		return err
	}
	if in.ID == "" {
		return backupCoded("args_invalid", "id is required")
	}
	return nil
}

func validateBackupDatabaseArgs(raw json.RawMessage) error {
	var in backupDatabaseArgs
	if err := decodeBackupArgs(raw, &in); err != nil {
		return err
	}
	if in.ServerID == "" || in.Database == "" {
		return backupCoded("args_invalid", "server_id and database are required")
	}
	return nil
}

func validateBackupListArgs(raw json.RawMessage) error {
	var in backupListArgs
	if err := decodeBackupArgs(raw, &in); err != nil {
		return err
	}
	if in.Kind != "" {
		if _, ok := backupListKinds[in.Kind]; !ok {
			return backupCoded("args_invalid", "kind must be panel, site or database")
		}
	}
	if in.Kind == "database" && (in.ServerID == "" || in.Database == "") {
		return backupCoded("args_invalid", "server_id and database are required for database backups")
	}
	return nil
}

// decodeBackupArgs is the strict JSON decoder used by every backup.* tool.
func decodeBackupArgs(raw json.RawMessage, dst any) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return backupCoded("args_invalid", "bad json: "+err.Error())
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return backupCoded("args_invalid", "request contains an extra JSON value")
	}
	return nil
}
