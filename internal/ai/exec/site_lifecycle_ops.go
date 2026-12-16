package exec

// The write half of the site lifecycle surface. Every call spends the agent's
// own approval tool: the destructive deletes/restores repeat the target id in
// the body or query exactly as the handler's §4.7 confirm rule expects, and the
// versioned writes fetch the current site version for expected_version.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"saopanel/pkg/agentapi"
	"saopanel/pkg/tool"
)

const (
	siteWriteTimeout  = 2 * time.Minute
	siteBackupTimeout = 5 * time.Minute
	siteLooseIDMax    = 128
)

type siteWriteSpec struct {
	method string
	path   string
	body   any
}

func (r *Runner) siteLifecycleWriteTools() []tool.Tool {
	return []tool.Tool{
		r.siteDeleteTool(), r.siteRestoreTool(), r.sitePurgeTool(),
		r.siteBackupCreateTool(), r.siteBackupRestoreTool(), r.siteBackupDeleteTool(),
		r.siteBackupCloneTool(), r.siteVersionRestoreTool(), r.siteCertDeleteTool(),
		r.siteSettingsTool(), r.siteDatabaseBindTool(), r.siteDatabaseUnbindTool(),
	}
}

func (r *Runner) siteWriteTool(name, title, desc, schema string, risk tool.Risk,
	approvalTool, approvalRisk string, timeout time.Duration,
	build func(context.Context, json.RawMessage) (siteWriteSpec, error)) tool.Tool {
	return tool.Tool{
		Name: name, Title: title, Desc: desc, Risk: risk,
		Schema: json.RawMessage(schema),
		Call: r.run("site", name, func(ctx context.Context, raw json.RawMessage) (any, error) {
			sp, err := build(ctx, raw)
			if err != nil {
				return nil, err
			}
			out, err := r.call(ctx, sp.method, sp.path, sp.body,
				approval(approvalTool, approvalRisk), timeout)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) siteDeleteTool() tool.Tool {
	return r.siteWriteTool("site.delete", "删除站点到回收站", "将站点配置归档到回收站并删除站点记录（DELETE /v1/sites/{id}）。"+
		"先读取当前 version 作为 expected_version，confirm 自动为站点 id；可用 site.restore 恢复。",
		siteIDRequiredSchema, tool.RiskDestructive, "sites.delete", "destructive", siteWriteTimeout,
		func(ctx context.Context, raw json.RawMessage) (siteWriteSpec, error) {
			var a siteIDArgs
			if err := decodeArgs(raw, &a); err != nil {
				return siteWriteSpec{}, argsErr(err)
			}
			id, err := siteID(a.ID)
			if err != nil {
				return siteWriteSpec{}, err
			}
			version, err := r.siteVersion(ctx, id)
			if err != nil {
				return siteWriteSpec{}, err
			}
			return siteWriteSpec{method: "DELETE", path: "/v1/sites/" + id,
				body: agentapi.SiteDelete{Confirm: id, ExpectedVersion: &version}}, nil
		})
}

func (r *Runner) siteRestoreTool() tool.Tool {
	return r.siteWriteTool("site.restore", "从回收站恢复站点", "恢复一个已删除的站点（POST /v1/sites/trash/{trash_id}/restore）。",
		siteTrashIDSchema, tool.RiskWrite, "sites.restore", "write", siteWriteTimeout,
		func(_ context.Context, raw json.RawMessage) (siteWriteSpec, error) {
			var a siteTrashArgs
			if err := decodeArgs(raw, &a); err != nil {
				return siteWriteSpec{}, argsErr(err)
			}
			trashID, err := pathIDArg("trash_id", a.TrashID, siteLooseIDMax)
			if err != nil {
				return siteWriteSpec{}, err
			}
			return siteWriteSpec{method: "POST", path: "/v1/sites/trash/" + trashID + "/restore",
				body: map[string]any{}}, nil
		})
}

func (r *Runner) sitePurgeTool() tool.Tool {
	return r.siteWriteTool("site.purge", "彻底清除回收站条目", "永久清除一个回收站条目（DELETE /v1/sites/trash/{trash_id}），不可恢复。",
		siteTrashIDSchema, tool.RiskDestructive, "sites.delete", "destructive", siteWriteTimeout,
		func(_ context.Context, raw json.RawMessage) (siteWriteSpec, error) {
			var a siteTrashArgs
			if err := decodeArgs(raw, &a); err != nil {
				return siteWriteSpec{}, argsErr(err)
			}
			trashID, err := pathIDArg("trash_id", a.TrashID, siteLooseIDMax)
			if err != nil {
				return siteWriteSpec{}, err
			}
			return siteWriteSpec{method: "DELETE", path: "/v1/sites/trash/" + trashID,
				body: agentapi.SiteDelete{Confirm: trashID}}, nil
		})
}

func (r *Runner) siteBackupCreateTool() tool.Tool {
	return r.siteWriteTool("site.backup.create", "创建站点备份", "同步打包站点配置与根目录为一个备份（POST /v1/sites/{id}/backups），可选 include_db 同时转储绑定的数据库。",
		siteBackupCreateSchema, tool.RiskWrite, "sites.backup", "write", siteBackupTimeout,
		func(_ context.Context, raw json.RawMessage) (siteWriteSpec, error) {
			var a siteBackupCreateArgs
			if err := decodeArgs(raw, &a); err != nil {
				return siteWriteSpec{}, argsErr(err)
			}
			id, err := siteID(a.ID)
			if err != nil {
				return siteWriteSpec{}, err
			}
			body := map[string]any{}
			if a.IncludeDB != nil {
				body["include_db"] = *a.IncludeDB
			}
			return siteWriteSpec{method: "POST", path: "/v1/sites/" + id + "/backups", body: body}, nil
		})
}

func (r *Runner) siteBackupRestoreTool() tool.Tool {
	return r.siteWriteTool("site.backup.restore", "恢复站点备份", "用站点备份恢复配置、根目录与数据库（POST /v1/sites/{id}/backups/{backup_id}/restore），"+
		"覆盖当前站点内容；confirm 自动为 backup_id。",
		siteBackupIDSchema, tool.RiskDestructive, "sites.backup.restore", "destructive", siteBackupTimeout,
		func(_ context.Context, raw json.RawMessage) (siteWriteSpec, error) {
			id, backupID, err := siteBackupTarget(raw)
			if err != nil {
				return siteWriteSpec{}, err
			}
			path := "/v1/sites/" + id + "/backups/" + backupID + "/restore"
			return siteWriteSpec{method: "POST", path: path,
				body: agentapi.SiteBackupRestore{Confirm: backupID}}, nil
		})
}

func (r *Runner) siteBackupDeleteTool() tool.Tool {
	return r.siteWriteTool("site.backup.delete", "删除站点备份", "停用并移除一个站点备份记录与其归档（DELETE /v1/sites/{id}/backups/{backup_id}）。",
		siteBackupIDSchema, tool.RiskWrite, "sites.backup.delete", "write", siteWriteTimeout,
		func(_ context.Context, raw json.RawMessage) (siteWriteSpec, error) {
			id, backupID, err := siteBackupTarget(raw)
			if err != nil {
				return siteWriteSpec{}, err
			}
			path := "/v1/sites/" + id + "/backups/" + backupID
			return siteWriteSpec{method: "DELETE", path: path,
				body: map[string]string{"confirm": backupID}}, nil
		})
}

// siteBackupTarget decodes and validates the shared {id, backup_id} pair.
func siteBackupTarget(raw json.RawMessage) (string, string, error) {
	var a siteBackupArgs
	if err := decodeArgs(raw, &a); err != nil {
		return "", "", argsErr(err)
	}
	id, err := siteID(a.ID)
	if err != nil {
		return "", "", err
	}
	backupID, err := pathIDArg("backup_id", a.BackupID, siteLooseIDMax)
	if err != nil {
		return "", "", err
	}
	return id, backupID, nil
}

func (r *Runner) siteBackupCloneTool() tool.Tool {
	t := r.siteWriteTool("site.backup.clone", "从备份克隆站点", "从源站点的一个备份创建新站点（POST /v1/sites/{id}/backups/{backup_id}/clone）；"+
		"new_site_id 必填，name/domains/root 可覆盖快照值。",
		siteBackupCloneSchema, tool.RiskWrite, "sites.backup.clone", "write", siteBackupTimeout,
		func(_ context.Context, raw json.RawMessage) (siteWriteSpec, error) {
			var a siteBackupCloneArgs
			if err := decodeArgs(raw, &a); err != nil {
				return siteWriteSpec{}, argsErr(err)
			}
			id, err := siteID(a.ID)
			if err != nil {
				return siteWriteSpec{}, err
			}
			backupID, err := pathIDArg("backup_id", a.BackupID, siteLooseIDMax)
			if err != nil {
				return siteWriteSpec{}, err
			}
			newID, err := siteID(a.NewSiteID)
			if err != nil {
				return siteWriteSpec{}, err
			}
			root, err := absPath("root", a.Root, false)
			if err != nil {
				return siteWriteSpec{}, err
			}
			if root != "" && hasControl(root) {
				return siteWriteSpec{}, fmt.Errorf("args_invalid: root contains control characters")
			}
			name := strings.TrimSpace(a.Name)
			if len(name) > 256 || hasControl(name) {
				return siteWriteSpec{}, fmt.Errorf("args_invalid: name is invalid or too long")
			}
			if a.Domains != nil && len(a.Domains) == 0 {
				return siteWriteSpec{}, fmt.Errorf("args_invalid: domains must not be empty when provided")
			}
			body := agentapi.SiteBackupClone{ID: newID, Name: name, Domains: a.Domains, Root: root}
			path := "/v1/sites/" + id + "/backups/" + backupID + "/clone"
			return siteWriteSpec{method: "POST", path: path, body: body}, nil
		})
	t.PathParams = []string{"root"}
	return t
}

func (r *Runner) siteVersionRestoreTool() tool.Tool {
	return r.siteWriteTool("site.version.restore", "恢复站点配置版本", "把某个历史配置版本作为新版本重新应用（POST /v1/sites/{id}/versions/{version}/restore）；"+
		"自动读取当前 version 作为 expected_version。",
		siteVersionGetSchema, tool.RiskWrite, "sites.restore", "write", siteWriteTimeout,
		func(ctx context.Context, raw json.RawMessage) (siteWriteSpec, error) {
			var a siteVersionArgs
			if err := decodeArgs(raw, &a); err != nil {
				return siteWriteSpec{}, argsErr(err)
			}
			id, err := siteID(a.ID)
			if err != nil {
				return siteWriteSpec{}, err
			}
			if a.Version < 1 {
				return siteWriteSpec{}, fmt.Errorf("args_invalid: version must be a positive integer")
			}
			version, err := r.siteVersion(ctx, id)
			if err != nil {
				return siteWriteSpec{}, err
			}
			path := "/v1/sites/" + id + "/versions/" + strconv.Itoa(a.Version) + "/restore"
			return siteWriteSpec{method: "POST", path: path,
				body: agentapi.SiteRestore{ExpectedVersion: &version}}, nil
		})
}

func (r *Runner) siteCertDeleteTool() tool.Tool {
	return r.siteWriteTool("site.cert.delete", "删除站点证书记录", "移除站点证书的元数据记录（DELETE /v1/sites/{id}/certificates）；不会删除 state/certs 下的密钥文件。",
		siteIDRequiredSchema, tool.RiskWrite, "sites.certificate", "write", siteWriteTimeout,
		func(_ context.Context, raw json.RawMessage) (siteWriteSpec, error) {
			return siteIDWriteSpec(raw, func(id string) string { return "/v1/sites/" + id + "/certificates" }, "DELETE")
		})
}

// siteIDWriteSpec validates the shared {id} body and returns one path write.
func siteIDWriteSpec(raw json.RawMessage, pathFn func(string) string, method string) (siteWriteSpec, error) {
	path, err := siteIDPath(raw, pathFn)
	if err != nil {
		return siteWriteSpec{}, err
	}
	return siteWriteSpec{method: method, path: path}, nil
}

func (r *Runner) siteSettingsTool() tool.Tool {
	return r.siteWriteTool("site.settings", "设置站点 HTTPS 开关", "设置站点的 force_https / hsts 开关（PUT /v1/sites/{id}/certificates/settings），"+
		"至少提供一个字段；自动读取当前 version 作为 expected_version。",
		siteSettingsSchema, tool.RiskWrite, "sites.update", "write", siteWriteTimeout,
		func(ctx context.Context, raw json.RawMessage) (siteWriteSpec, error) {
			var a siteSettingsArgs
			if err := decodeArgs(raw, &a); err != nil {
				return siteWriteSpec{}, argsErr(err)
			}
			id, err := siteID(a.ID)
			if err != nil {
				return siteWriteSpec{}, err
			}
			if a.ForceHTTPS == nil && a.HSTS == nil {
				return siteWriteSpec{}, fmt.Errorf("args_invalid: force_https or hsts is required")
			}
			version, err := r.siteVersion(ctx, id)
			if err != nil {
				return siteWriteSpec{}, err
			}
			path := "/v1/sites/" + id + "/certificates/settings"
			return siteWriteSpec{method: "PUT", path: path,
				body: agentapi.SiteCertificateSettings{ForceHTTPS: a.ForceHTTPS, HSTS: a.HSTS,
					ExpectedVersion: &version}}, nil
		})
}

func (r *Runner) siteDatabaseBindTool() tool.Tool {
	return r.siteWriteTool("site.database.bind", "站点绑定数据库", "把已注册数据库绑定到站点（POST /v1/sites/{id}/databases）。",
		siteDatabaseBindSchema, tool.RiskWrite, "sites.database", "write", siteWriteTimeout,
		func(_ context.Context, raw json.RawMessage) (siteWriteSpec, error) {
			var a siteDatabaseBindArgs
			if err := decodeArgs(raw, &a); err != nil {
				return siteWriteSpec{}, argsErr(err)
			}
			id, err := siteID(a.ID)
			if err != nil {
				return siteWriteSpec{}, err
			}
			databaseID, err := pathIDArg("database_id", a.DatabaseID, 64)
			if err != nil {
				return siteWriteSpec{}, err
			}
			serverID, err := pathIDArg("server_id", a.ServerID, 64)
			if err != nil {
				return siteWriteSpec{}, err
			}
			purpose := strings.TrimSpace(a.Purpose)
			if len(purpose) > 256 || hasControl(purpose) {
				return siteWriteSpec{}, fmt.Errorf("args_invalid: purpose is invalid or too long")
			}
			path := "/v1/sites/" + id + "/databases"
			return siteWriteSpec{method: "POST", path: path,
				body: agentapi.SiteDatabaseBind{DatabaseID: databaseID, ServerID: serverID,
					Purpose: purpose}}, nil
		})
}

func (r *Runner) siteDatabaseUnbindTool() tool.Tool {
	return r.siteWriteTool("site.database.unbind", "站点解绑数据库", "解除站点与一个数据库的绑定（DELETE /v1/sites/{id}/databases/{database_id}?confirm=…）；不会删除数据库本身。",
		siteDatabaseUnbindSchema, tool.RiskDestructive, "sites.database.delete", "destructive", siteWriteTimeout,
		func(_ context.Context, raw json.RawMessage) (siteWriteSpec, error) {
			var a siteDatabaseUnbindArgs
			if err := decodeArgs(raw, &a); err != nil {
				return siteWriteSpec{}, argsErr(err)
			}
			id, err := siteID(a.ID)
			if err != nil {
				return siteWriteSpec{}, err
			}
			databaseID, err := pathIDArg("database_id", a.DatabaseID, 64)
			if err != nil {
				return siteWriteSpec{}, err
			}
			q := url.Values{"confirm": {databaseID}}
			return siteWriteSpec{method: "DELETE",
				path: "/v1/sites/" + id + "/databases/" + databaseID + "?" + q.Encode()}, nil
		})
}
