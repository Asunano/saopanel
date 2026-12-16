package exec

// Host system skills: inventory, systemd services and /proc processes. The
// service action and process kill reuse the agent's validation (protected
// units/processes, typed confirm) while rejecting malformed input early so a
// bad unit or PID never reaches an approval card.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"saopanel/pkg/tool"
)

const (
	systemUnitMaxLen  = 128
	systemQueryMaxLen = 128
	systemLimitMax    = 500
)

var systemUnitPattern = regexp.MustCompile(`^[A-Za-z0-9_.@-]+$`)

type systemServicesArgs struct {
	Query string `json:"query,omitempty"`
	State string `json:"state,omitempty"`
	Limit *int   `json:"limit,omitempty"`
}

type systemProcessesArgs struct {
	Query string `json:"query,omitempty"`
	Sort  string `json:"sort,omitempty"`
	Limit *int   `json:"limit,omitempty"`
}

type systemServiceGetArgs struct {
	Unit string `json:"unit"`
}

type systemServiceActionArgs struct {
	Unit    string `json:"unit"`
	Action  string `json:"action"`
	Confirm string `json:"confirm,omitempty"`
}

type systemProcessKillArgs struct {
	PID int `json:"pid"`
}

const systemServicesSchema = `{"type":"object","properties":{
	"query":{"type":"string","description":"按单元名子串过滤，最多 128 字符"},
	"state":{"type":"string","enum":["all","active","inactive","failed","enabled","disabled"]},
	"limit":{"type":"integer","minimum":1,"maximum":500,"description":"最多返回多少条，默认 200"}}}`

const systemProcessesSchema = `{"type":"object","properties":{
	"query":{"type":"string","description":"按命令/用户等子串过滤，最多 128 字符"},
	"sort":{"type":"string","enum":["rss","cpu","pid"],"description":"排序字段，默认 rss"},
	"limit":{"type":"integer","minimum":1,"maximum":500,"description":"最多返回多少条，默认 200"}}}`

func (r *Runner) systemTools() []tool.Tool {
	return []tool.Tool{
		r.systemInventoryTool(), r.systemServicesTool(), r.systemServiceGetTool(),
		r.systemServiceTool(), r.systemProcessesTool(), r.systemProcessKillTool(),
	}
}

// systemUnitArg validates a systemd unit path segment: the agent additionally
// requires a .service suffix for actions, but the list/detail read accepts any
// unit-shaped name.
func systemUnitArg(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", fmt.Errorf("args_invalid: unit is required")
	}
	if len(v) > systemUnitMaxLen {
		return "", fmt.Errorf("args_invalid: unit is longer than %d bytes", systemUnitMaxLen)
	}
	if v == "." || v == ".." || !systemUnitPattern.MatchString(v) {
		return "", fmt.Errorf("args_invalid: unit must match [A-Za-z0-9_.@-]+")
	}
	return v, nil
}

// systemLimitValue checks one optional 1..500 limit.
func systemLimitValue(p *int) (int, bool, error) {
	if p == nil {
		return 0, false, nil
	}
	if *p < 1 || *p > systemLimitMax {
		return 0, false, fmt.Errorf("args_invalid: limit must be between 1 and %d", systemLimitMax)
	}
	return *p, true, nil
}

func checkSystemQuery(raw string) (string, error) {
	q := strings.TrimSpace(raw)
	if len(q) > systemQueryMaxLen {
		return "", fmt.Errorf("args_invalid: query is longer than %d bytes", systemQueryMaxLen)
	}
	return q, nil
}

func (r *Runner) systemInventoryTool() tool.Tool {
	return tool.Tool{
		Name: "system.inventory", Title: "节点清单概览", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "读取节点资源与对象计数清单（GET /v1/inventory）。",
		Schema: json.RawMessage(`{"type":"object","properties":{}}`),
		Call: r.run("system", "system.inventory", func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := decodeArgs(raw, &struct{}{}); err != nil {
				return nil, argsErr(err)
			}
			out, err := r.call(ctx, "GET", "/v1/inventory", nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) systemServicesTool() tool.Tool {
	return tool.Tool{
		Name: "system.services", Title: "列出系统服务", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "列出节点 systemd 服务（GET /v1/services?query=&state=&limit=），支持状态过滤与 1..500 上限。",
		Schema: json.RawMessage(systemServicesSchema),
		Call: r.run("system", "system.services", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a systemServicesArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			query, err := checkSystemQuery(a.Query)
			if err != nil {
				return nil, err
			}
			state := strings.ToLower(strings.TrimSpace(a.State))
			switch state {
			case "", "all", "active", "inactive", "failed", "enabled", "disabled":
			default:
				return nil, fmt.Errorf("args_invalid: state must be all, active, inactive, failed, enabled or disabled")
			}
			limit, hasLimit, err := systemLimitValue(a.Limit)
			if err != nil {
				return nil, err
			}
			q := url.Values{}
			if query != "" {
				q.Set("query", query)
			}
			if state != "" {
				q.Set("state", state)
			}
			if hasLimit {
				q.Set("limit", strconv.Itoa(limit))
			}
			out, err := r.call(ctx, "GET", withQuery("/v1/services", q), nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) systemServiceGetTool() tool.Tool {
	return tool.Tool{
		Name: "system.service.get", Title: "读取系统服务", Risk: tool.RiskRead, Idempotent: true,
		Desc: "读取一个 systemd 服务的状态（GET /v1/services/{unit}）；unit 必须精确匹配，如 nginx.service。",
		Schema: json.RawMessage(`{"type":"object","required":["unit"],"properties":{
			"unit":{"type":"string","description":"完整 unit 名，如 nginx.service"}}}`),
		Call: r.run("system", "system.service.get", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a systemServiceGetArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			unit, err := systemUnitArg(a.Unit)
			if err != nil {
				return nil, err
			}
			path := "/v1/services/" + url.PathEscape(unit)
			out, err := r.call(ctx, "GET", path, nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) systemServiceTool() tool.Tool {
	return tool.Tool{
		Name: "system.service", Title: "操作系统服务", Risk: tool.RiskWrite,
		Desc: "启动/停止/重启一个 systemd 服务（POST /v1/services/{unit}/{action}）。受保护单元与面板自身服务由节点再校验；" +
			"面板自身服务需在 confirm 重复 unit 名。",
		Schema: json.RawMessage(`{"type":"object","required":["unit","action"],"properties":{
			"unit":{"type":"string","description":"完整 unit 名，如 nginx.service"},
			"action":{"type":"string","enum":["start","stop","restart"]},
			"confirm":{"type":"string","description":"仅操作面板自身服务时需要重复 unit 名"}}}`),
		Call: r.run("system", "system.service", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a systemServiceActionArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			unit, err := systemUnitArg(a.Unit)
			if err != nil {
				return nil, err
			}
			action := strings.ToLower(strings.TrimSpace(a.Action))
			switch action {
			case "start", "stop", "restart":
			default:
				return nil, fmt.Errorf("args_invalid: action must be start, stop or restart")
			}
			body := map[string]any{}
			if confirm := strings.TrimSpace(a.Confirm); confirm != "" {
				body["confirm"] = confirm
			}
			path := "/v1/services/" + url.PathEscape(unit) + "/" + action
			out, err := r.call(ctx, "POST", path, body,
				approval("system.service", "write"), timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) systemProcessesTool() tool.Tool {
	return tool.Tool{
		Name: "system.processes", Title: "列出进程", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "列出节点进程（GET /v1/processes?query=&sort=&limit=），按 rss/cpu/pid 排序，limit 1..500。",
		Schema: json.RawMessage(systemProcessesSchema),
		Call: r.run("system", "system.processes", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a systemProcessesArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			query, err := checkSystemQuery(a.Query)
			if err != nil {
				return nil, err
			}
			sortKey := strings.ToLower(strings.TrimSpace(a.Sort))
			switch sortKey {
			case "", "rss", "cpu", "pid":
			default:
				return nil, fmt.Errorf("args_invalid: sort must be rss, cpu or pid")
			}
			limit, hasLimit, err := systemLimitValue(a.Limit)
			if err != nil {
				return nil, err
			}
			q := url.Values{}
			if query != "" {
				q.Set("query", query)
			}
			if sortKey != "" {
				q.Set("sort", sortKey)
			}
			if hasLimit {
				q.Set("limit", strconv.Itoa(limit))
			}
			out, err := r.call(ctx, "GET", withQuery("/v1/processes", q), nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) systemProcessKillTool() tool.Tool {
	return tool.Tool{
		Name: "system.process.kill", Title: "结束进程", Risk: tool.RiskDestructive,
		Desc: "向指定 PID 发送终止信号（DELETE /v1/processes/{pid}?confirm=pid）。受保护进程由节点拒绝；" +
			"PID 必须与 confirm 一致且不可恢复，先用 system.processes 确认目标。",
		Schema: json.RawMessage(`{"type":"object","required":["pid"],"properties":{
			"pid":{"type":"integer","minimum":1,"description":"目标进程 PID（十进制正整数）"}}}`),
		Call: r.run("system", "system.process.kill", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a systemProcessKillArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			if a.PID < 1 {
				return nil, fmt.Errorf("args_invalid: pid must be a positive integer")
			}
			pid := strconv.Itoa(a.PID)
			path := "/v1/processes/" + pid + "?confirm=" + pid
			out, err := r.call(ctx, "DELETE", path, nil,
				approval("system.process.kill", "destructive"), timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}
