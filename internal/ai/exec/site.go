package exec

// Site skills: preview a configuration, create it, re-apply an existing site and
// issue its certificate. Every write goes through the agent's own site routes,
// which render, run nginx -t and roll the file back on failure, so "rollback" is
// the agent's transaction rather than a second implementation here.
//
// The argument shapes and the two read tools live here; the write tools are in
// site_tools.go and the id/validation helpers in site_id.go.

import (
	"context"
	"encoding/json"
	"fmt"

	"saopanel/pkg/agentapi"
	"saopanel/pkg/tool"
)

// siteFields is the writable subset shared by preview/create/update.
type siteFields struct {
	ID         string   `json:"id,omitempty"`
	Name       string   `json:"name,omitempty"`
	Domains    []string `json:"domains"`
	Root       string   `json:"root,omitempty"`
	Runtime    string   `json:"runtime,omitempty"`
	PHPVersion string   `json:"php_version,omitempty"`
	Upstream   string   `json:"upstream,omitempty"`
	Category   string   `json:"category,omitempty"`
	TLS        bool     `json:"tls,omitempty"`
	ForceHTTPS bool     `json:"force_https,omitempty"`
	HSTS       bool     `json:"hsts,omitempty"`
	Listen     int      `json:"listen,omitempty"`
}

func (f siteFields) create() agentapi.SiteCreate {
	return agentapi.SiteCreate{
		ID: f.ID, Name: f.Name, Domains: f.Domains, Root: f.Root,
		Runtime: f.Runtime, PHPVersion: f.PHPVersion, Upstream: f.Upstream,
		Category: f.Category, TLS: f.TLS, ForceHTTPS: f.ForceHTTPS,
		HSTS: f.HSTS, Listen: f.Listen,
	}
}

// siteArgs is the create/preview argument set.
type siteArgs struct {
	siteFields
}

// siteApplyArgs is the update argument set: the same fields plus the id.
type siteApplyArgs struct {
	ID string `json:"id"`
	siteFields
}

type siteCertArgs struct {
	ID        string `json:"id"`
	Email     string `json:"email"`
	Directory string `json:"directory,omitempty"`
}

const siteSchema = `{"type":"object","required":["domains"],"properties":{
	"id":{"type":"string","description":"站点标识，默认由主域名原样派生（如 www.baidu.com、106.52.84.51）；小写字母/数字/点/连字符，最长 253"},
	"name":{"type":"string"},
	"domains":{"type":"array","items":{"type":"string"},"description":"主域名在第一位"},
	"root":{"type":"string","description":"站点根目录，省略时用节点默认 web 根"},
	"runtime":{"type":"string","enum":["static","php","proxy"],"description":"static 静态、php PHP、proxy 反向代理"},
	"php_version":{"type":"string","description":"PHP 版本，如 8.2；runtime=php 时使用"},
	"upstream":{"type":"string","description":"上游地址，如 127.0.0.1:3000、https://example.com/ 或 unix:/path；runtime=proxy 时使用"},
	"category":{"type":"string"},
	"tls":{"type":"boolean"},
	"force_https":{"type":"boolean"},
	"hsts":{"type":"boolean"},
	"listen":{"type":"integer","description":"监听端口，默认 80"}
}}`

// siteListSchema pages locally, not on the node: GET /v1/sites has no cursor and
// returns every site, so the tool must not pretend to forward limit/offset.
const siteListSchema = `{"type":"object","properties":{
	"limit":{"type":"integer","description":"最多返回多少条；面板侧截取，不发给节点"},
	"offset":{"type":"integer","description":"从第几条开始；面板侧截取，不发给节点"}
}}`

const siteGetSchema = `{"type":"object","required":["id"],"properties":{
	"id":{"type":"string","description":"站点标识（如 www.baidu.com、106.52.84.51 或 shop），小写字母/数字/点/连字符，最长 253"}
}}`

func (r *Runner) siteTools() []tool.Tool {
	return []tool.Tool{
		r.siteListTool(), r.siteGetTool(),
		r.sitePreviewTool(), r.siteCreateTool(), r.siteApplyTool(), r.siteCertTool(),
	}
}

// siteListTool lists the node's sites. It is the read a model needs before it
// proposes a create: the id and the domains must be known to be free, otherwise
// the approval card is spent on a call the agent will refuse.
func (r *Runner) siteListTool() tool.Tool {
	return tool.Tool{
		Name: "site.list", Title: "列出站点", Risk: tool.RiskRead, Idempotent: true,
		Desc: "列出节点上的全部站点（GET /v1/sites，按 id 升序，含 web_root/conf_dir）。" +
			"建站前先用它确认域名和将要派生的 id 未被占用。",
		Schema: json.RawMessage(siteListSchema),
		Call: r.run("site", "site.list", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a siteListArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			if a.Limit != nil && *a.Limit < 1 {
				return nil, fmt.Errorf("args_invalid: limit must be >= 1")
			}
			if a.Offset != nil && *a.Offset < 0 {
				return nil, fmt.Errorf("args_invalid: offset must be >= 0")
			}
			out, err := r.call(ctx, "GET", "/v1/sites", nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			var list struct {
				Items   []json.RawMessage `json:"items"`
				HasMore bool              `json:"has_more"`
				WebRoot string            `json:"web_root"`
				ConfDir string            `json:"conf_dir"`
			}
			if err := json.Unmarshal(out, &list); err != nil {
				return nil, fmt.Errorf("agent_bad_response: 站点列表不是预期的 JSON: %v", err)
			}
			total := len(list.Items)
			offset := 0
			if a.Offset != nil {
				offset = *a.Offset
			}
			if offset > total {
				offset = total
			}
			items := make([]json.RawMessage, 0, total-offset)
			items = append(items, list.Items[offset:]...)
			hasMore := list.HasMore
			if a.Limit != nil && *a.Limit < len(items) {
				items = items[:*a.Limit]
				hasMore = true
			}
			return siteListPage{Items: items, Total: total, Offset: offset,
				HasMore: hasMore, WebRoot: list.WebRoot, ConfDir: list.ConfDir}, nil
		}),
	}
}

// siteListArgs is the optional panel-side paging of site.list.
type siteListArgs struct {
	Limit  *int `json:"limit,omitempty"`
	Offset *int `json:"offset,omitempty"`
}

// siteListPage is site.list's answer: the agent's rows (or one slice) plus the
// counts a model needs to page without guessing.
type siteListPage struct {
	Items   []json.RawMessage `json:"items"`
	Total   int               `json:"total"`
	Offset  int               `json:"offset"`
	HasMore bool              `json:"has_more"`
	WebRoot string            `json:"web_root"`
	ConfDir string            `json:"conf_dir"`
}

// siteGetTool reads one site, which is how a model inspects an existing site
// (version, root, tls) before it proposes site.apply.
func (r *Runner) siteGetTool() tool.Tool {
	return tool.Tool{
		Name: "site.get", Title: "读取站点", Risk: tool.RiskRead, Idempotent: true,
		Desc: "读取单个站点的完整记录（GET /v1/sites/{id}）。id 是站点标识（通常就是域名，如 www.baidu.com 或 106.52.84.51）；" +
			"未知 id 返回 site_not_found。",
		Schema: json.RawMessage(siteGetSchema),
		Call: r.run("site", "site.get", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				ID string `json:"id"`
			}
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			id, err := siteID(a.ID)
			if err != nil {
				return nil, err
			}
			out, err := r.call(ctx, "GET", "/v1/sites/"+id, nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}
