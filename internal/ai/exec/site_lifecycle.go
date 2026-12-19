package exec

// Site lifecycle skills (P0 WS-C): the trash shelf, delete/restore/purge,
// backups, configuration versions, certificate metadata/settings and
// site-database bindings. Every tool maps to an existing /v1/sites route; the
// write half names the agent's own approval tool and risk class so a call the
// agent would refuse never spends a human approval.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"saopanel/pkg/tool"
)

const siteVersionLimitMax = 500

const (
	siteIDRequiredSchema     = `{"type":"object","required":["id"],"properties":{"id":{"type":"string","description":"站点标识（通常就是域名，如 www.baidu.com，最长 253）"}}}`
	siteTrashIDSchema        = `{"type":"object","required":["trash_id"],"properties":{"trash_id":{"type":"string","description":"回收站条目 id，取自 site.trash.list"}}}`
	siteBackupIDSchema       = `{"type":"object","required":["id","backup_id"],"properties":{"id":{"type":"string","description":"站点 id"},"backup_id":{"type":"string","description":"站点备份 id，取自 site.backups"}}}`
	siteBackupCreateSchema   = `{"type":"object","required":["id"],"properties":{"id":{"type":"string","description":"站点 id"},"include_db":{"type":"boolean","description":"是否同时打包站点绑定的数据库转储，默认 false"}}}`
	siteVersionsSchema       = `{"type":"object","required":["id"],"properties":{"id":{"type":"string","description":"站点 id"},"limit":{"type":"integer","minimum":1,"maximum":500,"description":"最多返回多少条历史版本，默认 100"}}}`
	siteVersionGetSchema     = `{"type":"object","required":["id","version"],"properties":{"id":{"type":"string","description":"站点 id"},"version":{"type":"integer","minimum":1,"description":"配置版本号，取自 site.versions"}}}`
	siteBackupCloneSchema    = `{"type":"object","required":["id","backup_id","new_site_id"],"properties":{"id":{"type":"string","description":"源站点 id"},"backup_id":{"type":"string","description":"源站点的备份 id"},"new_site_id":{"type":"string","description":"新站点标识（通常就是域名，如 www.baidu.com，最长 253）"},"name":{"type":"string","description":"新站点名称，省略沿用备份快照"},"domains":{"type":"array","items":{"type":"string"},"description":"新站点域名，省略沿用备份快照"},"root":{"type":"string","description":"新站点根目录绝对路径，省略使用默认 web 根下的 new_site_id"}}}`
	siteSettingsSchema       = `{"type":"object","required":["id"],"properties":{"id":{"type":"string","description":"站点 id"},"force_https":{"type":"boolean","description":"是否强制 HTTPS；与 hsts 至少提供一个"},"hsts":{"type":"boolean","description":"是否启用 HSTS；与 force_https 至少提供一个"}}}`
	siteDatabaseBindSchema   = `{"type":"object","required":["id","database_id","server_id"],"properties":{"id":{"type":"string","description":"站点 id"},"database_id":{"type":"string","description":"数据库 id，取自 database.databases"},"server_id":{"type":"string","description":"数据库服务器 id"},"purpose":{"type":"string","description":"该站点使用此数据库的用途备注"}}}`
	siteDatabaseUnbindSchema = `{"type":"object","required":["id","database_id"],"properties":{"id":{"type":"string","description":"站点 id"},"database_id":{"type":"string","description":"要解绑的数据库 id"}}}`
)

type siteIDArgs struct {
	ID string `json:"id"`
}

type siteTrashArgs struct {
	TrashID string `json:"trash_id"`
}

type siteBackupArgs struct {
	ID       string `json:"id"`
	BackupID string `json:"backup_id"`
}

type siteBackupCreateArgs struct {
	ID        string `json:"id"`
	IncludeDB *bool  `json:"include_db,omitempty"`
}

type siteVersionsArgs struct {
	ID    string `json:"id"`
	Limit *int   `json:"limit,omitempty"`
}

type siteVersionArgs struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
}

type siteBackupCloneArgs struct {
	ID        string   `json:"id"`
	BackupID  string   `json:"backup_id"`
	NewSiteID string   `json:"new_site_id"`
	Name      string   `json:"name,omitempty"`
	Domains   []string `json:"domains,omitempty"`
	Root      string   `json:"root,omitempty"`
}

type siteSettingsArgs struct {
	ID         string `json:"id"`
	ForceHTTPS *bool  `json:"force_https,omitempty"`
	HSTS       *bool  `json:"hsts,omitempty"`
}

type siteDatabaseBindArgs struct {
	ID         string `json:"id"`
	DatabaseID string `json:"database_id"`
	ServerID   string `json:"server_id"`
	Purpose    string `json:"purpose,omitempty"`
}

type siteDatabaseUnbindArgs struct {
	ID         string `json:"id"`
	DatabaseID string `json:"database_id"`
}

// pathIDArg validates one id that becomes a URL path segment. A segment may
// carry ':' (database ids do), but never a separator, dot segment, control or
// whitespace; the agent stays the authority on the id's resource semantics.
func pathIDArg(field, raw string, maxLen int) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", fmt.Errorf("args_invalid: %s is required", field)
	}
	if maxLen <= 0 {
		maxLen = 128
	}
	if len(v) > maxLen || hasControl(v) || v == "." || v == ".." ||
		strings.ContainsAny(v, "/\\?#%\" \t\r\n") {
		return "", fmt.Errorf("args_invalid: %s is not a valid path id", field)
	}
	return v, nil
}

// siteIDPath decodes the shared {id} schema and builds one child path.
func siteIDPath(raw json.RawMessage, pathFn func(string) string) (string, error) {
	var a siteIDArgs
	if err := decodeArgs(raw, &a); err != nil {
		return "", argsErr(err)
	}
	id, err := siteID(a.ID)
	if err != nil {
		return "", err
	}
	return pathFn(id), nil
}

func (r *Runner) siteLifecycleTools() []tool.Tool {
	out := r.siteLifecycleReadTools()
	return append(out, r.siteLifecycleWriteTools()...)
}

func (r *Runner) siteLifecycleReadTools() []tool.Tool {
	return []tool.Tool{
		r.siteTrashListTool(), r.siteBackupsTool(), r.siteBackupGetTool(),
		r.siteVersionsTool(), r.siteVersionGetTool(), r.siteCertGetTool(),
		r.siteDatabasesTool(),
	}
}

func (r *Runner) siteReadTool(name, title, desc, schema string,
	build func(json.RawMessage) (string, error)) tool.Tool {
	return tool.Tool{
		Name: name, Title: title, Risk: tool.RiskRead, Idempotent: true,
		Desc: desc, Schema: json.RawMessage(schema),
		Call: r.run("site", name, func(ctx context.Context, raw json.RawMessage) (any, error) {
			path, err := build(raw)
			if err != nil {
				return nil, err
			}
			out, err := r.call(ctx, "GET", path, nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) siteTrashListTool() tool.Tool {
	return r.siteReadTool("site.trash.list", "回收站站点列表",
		"列出已归档到回收站的站点条目及过期时间（GET /v1/sites/trash）。",
		`{"type":"object","properties":{}}`,
		func(raw json.RawMessage) (string, error) {
			if err := decodeArgs(raw, &struct{}{}); err != nil {
				return "", argsErr(err)
			}
			return "/v1/sites/trash", nil
		})
}

func (r *Runner) siteBackupsTool() tool.Tool {
	return r.siteReadTool("site.backups", "站点备份列表",
		"列出站点的备份目录（GET /v1/sites/{id}/backups），按时间倒序。",
		siteIDRequiredSchema,
		func(raw json.RawMessage) (string, error) {
			return siteIDPath(raw, func(id string) string { return "/v1/sites/" + id + "/backups" })
		})
}

func (r *Runner) siteBackupGetTool() tool.Tool {
	return r.siteReadTool("site.backup.get", "读取站点备份",
		"读取站点的一个备份记录（GET /v1/sites/{id}/backups/{backup_id}）。",
		siteBackupIDSchema,
		func(raw json.RawMessage) (string, error) {
			var a siteBackupArgs
			if err := decodeArgs(raw, &a); err != nil {
				return "", argsErr(err)
			}
			id, err := siteID(a.ID)
			if err != nil {
				return "", err
			}
			backupID, err := pathIDArg("backup_id", a.BackupID, 128)
			if err != nil {
				return "", err
			}
			return "/v1/sites/" + id + "/backups/" + backupID, nil
		})
}

func (r *Runner) siteVersionsTool() tool.Tool {
	return r.siteReadTool("site.versions", "站点配置版本列表",
		"列出一个站点的配置历史版本（GET /v1/sites/{id}/versions?limit=），最多 500 条。",
		siteVersionsSchema,
		func(raw json.RawMessage) (string, error) {
			var a siteVersionsArgs
			if err := decodeArgs(raw, &a); err != nil {
				return "", argsErr(err)
			}
			id, err := siteID(a.ID)
			if err != nil {
				return "", err
			}
			q := url.Values{}
			if a.Limit != nil {
				if *a.Limit < 1 || *a.Limit > siteVersionLimitMax {
					return "", fmt.Errorf("args_invalid: limit must be between 1 and %d", siteVersionLimitMax)
				}
				q.Set("limit", strconv.Itoa(*a.Limit))
			}
			return withQuery("/v1/sites/"+id+"/versions", q), nil
		})
}

func (r *Runner) siteVersionGetTool() tool.Tool {
	return r.siteReadTool("site.version.get", "读取站点配置版本",
		"读取站点一个配置历史版本的详情与渲染配置（GET /v1/sites/{id}/versions/{version}）。",
		siteVersionGetSchema,
		func(raw json.RawMessage) (string, error) {
			var a siteVersionArgs
			if err := decodeArgs(raw, &a); err != nil {
				return "", argsErr(err)
			}
			id, err := siteID(a.ID)
			if err != nil {
				return "", err
			}
			if a.Version < 1 {
				return "", fmt.Errorf("args_invalid: version must be a positive integer")
			}
			return "/v1/sites/" + id + "/versions/" + strconv.Itoa(a.Version), nil
		})
}

func (r *Runner) siteCertGetTool() tool.Tool {
	return r.siteReadTool("site.cert.get", "读取站点证书",
		"读取站点已记录证书的元数据（GET /v1/sites/{id}/certificates）；无证书记录返回 certificate_not_found。",
		siteIDRequiredSchema,
		func(raw json.RawMessage) (string, error) {
			return siteIDPath(raw, func(id string) string { return "/v1/sites/" + id + "/certificates" })
		})
}

func (r *Runner) siteDatabasesTool() tool.Tool {
	return r.siteReadTool("site.databases", "站点数据库绑定列表",
		"列出站点绑定的数据库（GET /v1/sites/{id}/databases）。",
		siteIDRequiredSchema,
		func(raw json.RawMessage) (string, error) {
			return siteIDPath(raw, func(id string) string { return "/v1/sites/" + id + "/databases" })
		})
}
