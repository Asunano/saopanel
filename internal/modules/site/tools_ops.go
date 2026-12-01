package site

// The diagnostic and reload tools the assistant uses on a single site.
//
// These are thin adapters over the operations already used by the page: the
// conflict check, the nginx config test, and the fixed agent reload command.
// They add no second implementation of any of those behaviours.

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"saopanel/pkg/tool"
)

var siteToolSiteIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

const siteToolIDSchema = `{"type":"object","additionalProperties":false,"required":["id"],
	"properties":{"id":{"type":"string","description":"site id"}}}`

type siteConflictResult struct {
	SiteID    string     `json:"site_id"`
	Domains   []string   `json:"domains"`
	Conflicts []string   `json:"conflicts"`
	Nginx     NginxState `json:"nginx"`
}

type siteNginxTestResult struct {
	OK     bool   `json:"ok"`
	Code   string `json:"code,omitempty"`
	Msg    string `json:"msg,omitempty"`
	Bin    string `json:"bin,omitempty"`
	Blocks int    `json:"blocks"`
}

type siteReloadResult struct {
	OK     bool   `json:"ok"`
	Scope  string `json:"scope"`
	SiteID string `json:"site_id,omitempty"`
	Output string `json:"output,omitempty"`
}

func (m *Module) conflictsTool() tool.Tool {
	return tool.Tool{
		Name: "site.conflicts", Title: "检测站点冲突", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "读取站点域名与 nginx -T 中的其他 server_name 是否冲突；不读取配置文件内容",
		Schema: json.RawMessage(siteToolIDSchema),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID string `json:"id"`
			}
			if err := decodeStrictSiteArgs(raw, &in); err != nil {
				return nil, err
			}
			if !siteToolSiteIDPattern.MatchString(in.ID) {
				return nil, coded("args_invalid", "id must be 1-32 lowercase letters, digits or hyphens")
			}
			return m.siteConflicts(ctx, in.ID)
		},
	}
}

func (m *Module) siteConflicts(ctx context.Context, id string) (siteConflictResult, error) {
	st, err := m.store()
	if err != nil {
		return siteConflictResult{}, err
	}
	row, err := st.Get(ctx, id)
	if err != nil {
		if isSiteNotFound(err) {
			return siteConflictResult{}, coded(CodeSiteNotFound, err.Error())
		}
		return siteConflictResult{}, err
	}
	_, state := m.nginx(ctx)
	var conflicts []string
	if state.OK {
		conflicts = m.conflicts(ctx, row)
	}
	if conflicts == nil {
		conflicts = []string{}
	}
	return siteConflictResult{
		SiteID: row.ID, Domains: row.Domains, Conflicts: conflicts, Nginx: state,
	}, nil
}

func (m *Module) nginxTestTool() tool.Tool {
	return tool.Tool{
		Name: "site.nginx_test", Title: "校验 nginx 配置", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "触发固定 agent 的 nginx -t/-T 校验，只返回通过状态、错误原因和 server 块数量",
		Schema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct{}
			if err := decodeStrictSiteArgs(raw, &in); err != nil {
				return nil, err
			}
			blocks, state := m.nginx(ctx)
			return siteNginxTestResult{
				OK: state.OK, Code: state.Code, Msg: state.Msg, Bin: state.Bin,
				Blocks: len(blocks),
			}, nil
		},
	}
}

func (m *Module) reloadTool() tool.Tool {
	return tool.Tool{
		Name: "site.reload", Title: "重载 nginx", Risk: tool.RiskWrite, Idempotent: false,
		Desc: "先执行 nginx -t，再整机 reload；confirm 填 nginx，或填站点 id 以先校验站点存在",
		Schema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["confirm"],
			"properties":{"confirm":{"type":"string","minLength":1,"maxLength":32,
			"description":"site id, or nginx for a whole-nginx reload"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				Confirm string `json:"confirm"`
			}
			if err := decodeStrictSiteArgs(raw, &in); err != nil {
				return nil, err
			}
			scope, siteID, err := m.reloadScope(ctx, in.Confirm)
			if err != nil {
				return nil, err
			}
			res, err := m.reloadNginx(ctx)
			if err != nil {
				return nil, err
			}
			res.Scope, res.SiteID = scope, siteID
			return res, nil
		},
	}
}

func (m *Module) reloadScope(ctx context.Context, confirm string) (string, string, error) {
	if confirm == "" {
		return "", "", coded(CodeConfirmRequired, "confirm must be a site id or nginx")
	}
	if confirm == "nginx" {
		return "nginx", "", nil
	}
	if !siteToolSiteIDPattern.MatchString(confirm) {
		return "", "", coded("args_invalid", "confirm must be a site id or nginx")
	}
	st, err := m.store()
	if err != nil {
		return "", "", err
	}
	if _, err := st.Get(ctx, confirm); err != nil {
		if isSiteNotFound(err) {
			return "", "", coded(CodeSiteNotFound, "site not found: "+confirm)
		}
		return "", "", err
	}
	return "site", confirm, nil
}

func (m *Module) reloadNginx(ctx context.Context) (siteReloadResult, error) {
	c, err := m.caller()
	if err != nil {
		return siteReloadResult{}, err
	}
	_, data, err := c.Call(ctx, "site.reload", nil)
	if err != nil {
		return siteReloadResult{}, linkError("site.reload", err)
	}
	var res struct {
		OK     bool   `json:"ok"`
		Code   string `json:"code"`
		Msg    string `json:"msg"`
		Output string `json:"output"`
	}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &res); err != nil {
			return siteReloadResult{}, fmt.Errorf("site.reload: bad agent answer: %w", err)
		}
	}
	if !res.OK {
		code := res.Code
		if code == "" {
			code = "nginx_reload_failed"
		}
		return siteReloadResult{OK: false, Output: res.Output},
			coded(code, reloadFailure(res.Msg, res.Output))
	}
	return siteReloadResult{OK: true, Output: res.Output}, nil
}

func reloadFailure(msg, output string) string {
	msg = strings.TrimSpace(msg)
	output = strings.TrimSpace(output)
	if output == "" || strings.Contains(msg, output) {
		return msg
	}
	if msg == "" {
		return truncateSiteText(output, 2048)
	}
	return msg + ": " + truncateSiteText(output, 2048)
}

func truncateSiteText(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit]) + "…"
}
