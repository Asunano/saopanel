package exec

// Database skills: list databases, dump one, export it as a downloadable
// artefact, and restore (import) one from an existing backup. The agent exposes
// backing up and restoring; "export" here is "produce a dump the operator can
// download", which is the same queued job plus the panel download address.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"saopanel/pkg/tool"
)

type dbListArgs struct {
	ServerID string `json:"server_id,omitempty"`
}

type dbBackupArgs struct {
	DatabaseID string `json:"database_id"`
	Name       string `json:"name,omitempty"`
}

type dbImportArgs struct {
	BackupID string `json:"backup_id"`
}

type backupAccepted struct {
	JobID    string `json:"job_id"`
	BackupID string `json:"backup_id"`
}

func (r *Runner) databaseTools() []tool.Tool {
	return []tool.Tool{
		r.databaseListTool(), r.databaseBackupTool(), r.databaseExportTool(), r.databaseImportTool(),
	}
}

func (r *Runner) databaseListTool() tool.Tool {
	return tool.Tool{
		Name: "database.list", Title: "数据库列表", Risk: tool.RiskRead, Idempotent: true,
		Desc: "列出数据库服务器（GET /v1/database/servers），或某个服务器下的库（GET /v1/database/servers/{id}/databases）。",
		Schema: json.RawMessage(`{"type":"object","properties":{
			"server_id":{"type":"string","description":"省略时列出服务器"}}}`),
		Call: r.run("database", "database.list", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a dbListArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			path := "/v1/database/servers"
			if id := strings.TrimSpace(a.ServerID); id != "" {
				seg, err := idSegment("server_id", id)
				if err != nil {
					return nil, err
				}
				path += "/" + seg + "/databases"
			}
			out, err := r.call(ctx, "GET", path, nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) databaseBackupTool() tool.Tool {
	return tool.Tool{
		Name: "database.backup", Title: "备份数据库", Risk: tool.RiskWrite,
		Desc: "为一个数据库排队生成转储（POST /v1/database/databases/{id}/backups，202 返回 job_id/backup_id）。",
		Schema: json.RawMessage(`{"type":"object","required":["database_id"],"properties":{
			"database_id":{"type":"string"},"name":{"type":"string","description":"备份名，省略时自动生成"}}}`),
		Call: r.run("database", "database.backup", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a dbBackupArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			id, err := idSegment("database_id", a.DatabaseID)
			if err != nil {
				return nil, err
			}
			return r.backup(ctx, id, a.Name)
		}),
	}
}

func (r *Runner) databaseExportTool() tool.Tool {
	return tool.Tool{
		Name: "database.export", Title: "导出数据库转储", Risk: tool.RiskWrite,
		Desc: "生成数据库转储并返回可下载地址（POST /v1/database/databases/{id}/backups，下载走面板 /api/v1/database/backups/{backup}/download）。",
		Schema: json.RawMessage(`{"type":"object","required":["database_id"],"properties":{
			"database_id":{"type":"string"},"name":{"type":"string"}}}`),
		Call: r.run("database", "database.export", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a dbBackupArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			id, err := idSegment("database_id", a.DatabaseID)
			if err != nil {
				return nil, err
			}
			out, err := r.backup(ctx, id, a.Name)
			if err != nil {
				return nil, err
			}
			accepted, _ := out.(backupAccepted)
			if accepted.BackupID != "" {
				return map[string]any{
					"backup_id": accepted.BackupID, "job_id": accepted.JobID,
					"download_path": "/api/v1/database/backups/" + accepted.BackupID + "/download",
				}, nil
			}
			return out, nil
		}),
	}
}

func (r *Runner) databaseImportTool() tool.Tool {
	return tool.Tool{
		Name: "database.import", Title: "导入（恢复）数据库", Risk: tool.RiskDestructive,
		Desc: "用已有备份恢复一个数据库，覆盖当前数据（POST /v1/database/backups/{id}/restore，202 返回 job_id）。不可回滚。",
		Schema: json.RawMessage(`{"type":"object","required":["backup_id"],"properties":{
			"backup_id":{"type":"string","description":"取自 database.backup 的 backup_id"}}}`),
		Call: r.run("database", "database.import", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a dbImportArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			id, err := idSegment("backup_id", a.BackupID)
			if err != nil {
				return nil, err
			}
			// A restore repeats the backup id in the body: the agent's §4.7
			// confirm rule derives the target from the route, so a body that
			// names a different archive is refused before the token is spent.
			out, err := r.call(ctx, "POST", "/v1/database/backups/"+id+"/restore",
				map[string]string{"confirm": id}, approval("database.restore", "destructive"), 2*time.Minute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

// backup queues one dump and returns the accepted pair.
func (r *Runner) backup(ctx context.Context, databaseID, name string) (any, error) {
	body := map[string]string{}
	if n := strings.TrimSpace(name); n != "" {
		body["name"] = n
	}
	out, err := r.call(ctx, "POST", "/v1/database/databases/"+databaseID+"/backups",
		body, approval("database.backup", "write"), 2*time.Minute)
	if err != nil {
		return nil, err
	}
	var accepted backupAccepted
	if err := json.Unmarshal(out, &accepted); err != nil {
		return nil, fmt.Errorf("agent_bad_response: 备份响应缺少 job_id：%v", err)
	}
	return accepted, nil
}
