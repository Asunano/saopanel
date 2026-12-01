package site

// The assistant's backup surface. Creating a backup and restoring one both
// wait for the existing durable backup jobs; the HTTP and tool paths share the
// same service so there is no second implementation to drift.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"sort"
	"time"

	"saopanel/internal/core/approval"
	sitemodel "saopanel/internal/site"
	"saopanel/pkg/tool"
)

var (
	siteBackupSiteIDPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	siteBackupBackupIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
)

type siteBackupListResult struct {
	Backups []sitemodel.BackupMeta `json:"backups"`
	Count   int                    `json:"count"`
}

func (m *Module) backupCreateTool() tool.Tool {
	return tool.Tool{
		Name: "site.backup_create", Title: "创建站点备份", Risk: tool.RiskWrite,
		Idempotent: false, Timeout: 31 * time.Minute,
		Desc: "备份站点配置与文件；include_db 为 true 时同时备份已绑定数据库。返回备份 id 与 job id",
		Schema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["id"],
			"properties":{"id":{"type":"string"},"include_db":{"type":"boolean"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID        string `json:"id"`
				IncludeDB bool   `json:"include_db"`
			}
			if err := decodeStrictSiteArgs(raw, &in); err != nil {
				return nil, err
			}
			if !siteBackupSiteIDPattern.MatchString(in.ID) {
				return nil, coded("args_invalid", "id must be 1-32 lowercase letters, digits or hyphens")
			}
			return m.CreateBackup(ctx, in.ID, "ai", "site.backup_create",
				approval.IDFrom(ctx), in.IncludeDB)
		},
	}
}

func (m *Module) backupListTool() tool.Tool {
	return tool.Tool{
		Name: "site.backup_list", Title: "列出站点备份", Risk: tool.RiskRead,
		Idempotent: true,
		Desc:       "列出某个站点的备份；省略 id 时列出全部现有站点的备份，按创建时间倒序",
		Schema: json.RawMessage(`{"type":"object","additionalProperties":false,
			"properties":{"id":{"type":"string"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID string `json:"id"`
			}
			if err := decodeStrictSiteArgs(raw, &in); err != nil {
				return nil, err
			}
			if in.ID != "" && !siteBackupSiteIDPattern.MatchString(in.ID) {
				return nil, coded("args_invalid", "id must be 1-32 lowercase letters, digits or hyphens")
			}
			return m.siteBackupsForTool(ctx, in.ID)
		},
	}
}

func (m *Module) backupRestoreTool() tool.Tool {
	return tool.Tool{
		Name: "site.backup_restore", Title: "恢复站点备份", Risk: tool.RiskDestructive,
		Idempotent: false, Timeout: 31 * time.Minute,
		Desc: "用备份恢复站点文件与配置；confirm 必须等于备份所属站点 id。失败保留当前站点状态",
		Schema: json.RawMessage(`{"type":"object","additionalProperties":false,
			"required":["backup_id","confirm"],"properties":{
			"backup_id":{"type":"string"},
			"confirm":{"type":"string","description":"the site id this backup belongs to"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				BackupID string `json:"backup_id"`
				Confirm  string `json:"confirm"`
			}
			if err := decodeStrictSiteArgs(raw, &in); err != nil {
				return nil, err
			}
			if !siteBackupBackupIDPattern.MatchString(in.BackupID) {
				return nil, coded("args_invalid", "backup_id is invalid")
			}
			if in.Confirm == "" {
				return nil, coded(CodeConfirmRequired, "confirm must equal the site id")
			}
			return m.RestoreBackup(ctx, in.BackupID, in.Confirm, "ai",
				"site.backup_restore", approval.IDFrom(ctx))
		},
	}
}

func (m *Module) siteBackupsForTool(ctx context.Context, siteID string) (siteBackupListResult, error) {
	if siteID != "" {
		res, err := m.Backups(ctx, siteID)
		if err != nil {
			if isSiteNotFound(err) {
				return siteBackupListResult{}, coded(CodeSiteNotFound, err.Error())
			}
			return siteBackupListResult{}, err
		}
		return siteBackupListResult{Backups: res.Backups, Count: len(res.Backups)}, nil
	}
	st, err := m.store()
	if err != nil {
		return siteBackupListResult{}, err
	}
	bs, err := m.backupStore()
	if err != nil {
		return siteBackupListResult{}, err
	}
	sites, err := st.List(ctx)
	if err != nil {
		return siteBackupListResult{}, err
	}
	all := make([]sitemodel.BackupMeta, 0, len(sites))
	for _, site := range sites {
		list, err := bs.ListBackups(ctx, site.ID)
		if err != nil {
			return siteBackupListResult{}, err
		}
		for i := range list {
			m.enrichBackupMeta(&list[i])
		}
		all = append(all, list...)
	}
	sort.SliceStable(all, func(i, j int) bool {
		return all[i].CreatedAt.After(all[j].CreatedAt)
	})
	return siteBackupListResult{Backups: all, Count: len(all)}, nil
}

func isSiteNotFound(err error) bool {
	return errors.Is(err, sitemodel.ErrNotFound)
}

func decodeStrictSiteArgs(raw json.RawMessage, dst any) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return coded("args_invalid", "bad json: "+err.Error())
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return coded("args_invalid", "request contains an extra JSON value")
		}
		return coded("args_invalid", "bad json: "+err.Error())
	}
	return nil
}
