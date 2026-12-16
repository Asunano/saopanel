package exec

// Log skills: list log sources, tail/query/summarise/group errors of one
// registered source, read the agent audit chain, and manage the log lifecycle
// and panel self-backups. Every route is the agent's existing /v1/logs surface;
// source ids are query values and are validated/escaped before the call.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"saopanel/pkg/tool"
)

const (
	logLinesDefault     = 100
	logLinesMax         = 2000
	logSourceMaxLen     = 256
	logSummaryMaxWindow = 8 << 20
	logAuditMaxSize     = 200
	logLifecycleDirsMax = 32
)

type logsSourceLinesArgs struct {
	Source string `json:"source"`
	Lines  *int   `json:"lines,omitempty"`
}

type logsQueryArgs struct {
	Source string `json:"source"`
	Grep   string `json:"grep,omitempty"`
	Lines  *int   `json:"lines,omitempty"`
}

type logsSummaryArgs struct {
	Source string `json:"source"`
	Window *int64 `json:"window,omitempty"`
}

type logsAuditArgs struct {
	Event string `json:"event,omitempty"`
	Page  *int   `json:"page,omitempty"`
	Size  *int   `json:"size,omitempty"`
}

type logLifecyclePolicy struct {
	Enabled    bool     `json:"enabled"`
	Dirs       []string `json:"dirs"`
	MaxSizeMB  int      `json:"max_size_mb"`
	MaxAgeDays int      `json:"max_age_days"`
	KeepFiles  int      `json:"keep_files"`
	Compress   bool     `json:"compress"`
	Schedule   string   `json:"schedule"`
}

const logLinesSchema = `{"type":"object","required":["source"],"properties":{"source":{"type":"string","description":"日志源 id，取自 logs.sources"},"lines":{"type":"integer","minimum":1,"maximum":2000,"description":"返回末尾多少行，默认 100"}}}`
const logQuerySchema = `{"type":"object","required":["source"],"properties":{"source":{"type":"string","description":"日志源 id，取自 logs.sources"},"grep":{"type":"string","description":"区分大小写的子串过滤，省略不过滤"},"lines":{"type":"integer","minimum":1,"maximum":2000,"description":"扫描末尾多少行，默认 100"}}}`
const logSummarySchema = `{"type":"object","required":["source"],"properties":{"source":{"type":"string","description":"日志源 id，取自 logs.sources"},"window":{"type":"integer","minimum":1,"maximum":8388608,"description":"摘要回显的字节窗口，默认 4 MiB，上限 8 MiB"}}}`
const logAuditSchema = `{"type":"object","properties":{"event":{"type":"string","description":"按事件名精确过滤"},"page":{"type":"integer","minimum":1,"description":"页码，默认 1"},"size":{"type":"integer","minimum":1,"maximum":200,"description":"每页条数，默认 50，上限 200"}}}`
const logLifecycleSchema = `{"type":"object","required":["max_size_mb","max_age_days","keep_files"],"properties":{"enabled":{"type":"boolean"},"dirs":{"type":"array","items":{"type":"string"},"description":"允许的绝对日志目录，最多 32 个；省略用节点默认目录"},"max_size_mb":{"type":"integer","minimum":1,"maximum":1024},"max_age_days":{"type":"integer","minimum":1,"maximum":3650},"keep_files":{"type":"integer","minimum":1,"maximum":100},"compress":{"type":"boolean"},"schedule":{"type":"string","enum":["hourly","daily"]}}}`

func (r *Runner) logsTools() []tool.Tool {
	return []tool.Tool{
		r.logsSourcesTool(), r.logsTailTool(), r.logsQueryTool(), r.logsSummaryTool(),
		r.logsErrorsTool(), r.logsAuditTool(), r.logsLifecycleGetTool(),
		r.logsLifecycleWriteTool(), r.logsLifecycleRunTool(),
		r.logsPanelBackupsTool(), r.logsPanelBackupRunTool(),
	}
}

// withQuery joins a path and already-validated query values.
func withQuery(path string, q url.Values) string {
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

// hasControl reports C0/DEL bytes, which none of the text arguments accept.
func hasControl(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// logSourceArg validates one registered source id. It is a query value, never
// a path; registered ids never contain separators.
func logSourceArg(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", fmt.Errorf("args_invalid: source is required")
	}
	if len(v) > logSourceMaxLen || hasControl(v) || strings.ContainsAny(v, "/\\") {
		return "", fmt.Errorf("args_invalid: source is not a valid log source id")
	}
	return v, nil
}

// logLinesValue resolves the optional lines argument (default 100, 1..2000).
func logLinesValue(p *int) (int, error) {
	if p == nil {
		return logLinesDefault, nil
	}
	if *p < 1 || *p > logLinesMax {
		return 0, fmt.Errorf("args_invalid: lines must be between 1 and %d", logLinesMax)
	}
	return *p, nil
}

// logsEmptyReadTool builds a no-argument GET read under the logs namespace.
func (r *Runner) logsEmptyReadTool(name, title, desc, path string) tool.Tool {
	return tool.Tool{
		Name: name, Title: title, Risk: tool.RiskRead, Idempotent: true, Desc: desc,
		Schema: json.RawMessage(`{"type":"object","properties":{}}`),
		Call: r.run("logs", name, func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := decodeArgs(raw, &struct{}{}); err != nil {
				return nil, argsErr(err)
			}
			out, err := r.call(ctx, "GET", path, nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

// logsEmptyWriteTool builds a bodyless POST write ({} body) under logs.
func (r *Runner) logsEmptyWriteTool(name, title, desc, path, approvalTool string) tool.Tool {
	return tool.Tool{
		Name: name, Title: title, Risk: tool.RiskWrite, Desc: desc,
		Schema: json.RawMessage(`{"type":"object","properties":{}}`),
		Call: r.run("logs", name, func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := decodeArgs(raw, &struct{}{}); err != nil {
				return nil, argsErr(err)
			}
			out, err := r.call(ctx, "POST", path, map[string]any{},
				approval(approvalTool, "write"), timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) logsSourcesTool() tool.Tool {
	return r.logsEmptyReadTool("logs.sources", "列出日志源",
		"列出节点已注册的日志源（GET /v1/logs/sources）。tail/query/summary/errors 的 source 参数取自这里的 id。",
		"/v1/logs/sources")
}

func (r *Runner) logsTailTool() tool.Tool {
	return tool.Tool{
		Name: "logs.tail", Title: "读取日志末尾", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "读取一个日志源的最后若干行（GET /v1/logs/tail?source=&lines=），默认 100 行、上限 2000 行。",
		Schema: json.RawMessage(logLinesSchema),
		Call: r.run("logs", "logs.tail", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a logsSourceLinesArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			src, err := logSourceArg(a.Source)
			if err != nil {
				return nil, err
			}
			lines, err := logLinesValue(a.Lines)
			if err != nil {
				return nil, err
			}
			q := url.Values{"source": {src}, "lines": {fmt.Sprint(lines)}}
			out, err := r.call(ctx, "GET", withQuery("/v1/logs/tail", q), nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) logsQueryTool() tool.Tool {
	return tool.Tool{
		Name: "logs.query", Title: "过滤查询日志", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "在一个日志源的末尾窗口内按区分大小写的子串过滤（GET /v1/logs/query?source=&grep=&lines=），默认 100 行、上限 2000 行。",
		Schema: json.RawMessage(logQuerySchema),
		Call: r.run("logs", "logs.query", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a logsQueryArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			src, err := logSourceArg(a.Source)
			if err != nil {
				return nil, err
			}
			lines, err := logLinesValue(a.Lines)
			if err != nil {
				return nil, err
			}
			q := url.Values{"source": {src}, "lines": {fmt.Sprint(lines)}}
			if a.Grep != "" {
				q.Set("grep", a.Grep)
			}
			out, err := r.call(ctx, "GET", withQuery("/v1/logs/query", q), nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) logsSummaryTool() tool.Tool {
	return tool.Tool{
		Name: "logs.summary", Title: "日志摘要", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "汇总一个访问日志源的末尾窗口（GET /v1/logs/summary?source=&window=）：状态码、Top URL/IP/UA 与小时分布。",
		Schema: json.RawMessage(logSummarySchema),
		Call: r.run("logs", "logs.summary", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a logsSummaryArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			src, err := logSourceArg(a.Source)
			if err != nil {
				return nil, err
			}
			q := url.Values{"source": {src}}
			if a.Window != nil {
				if *a.Window < 1 || *a.Window > logSummaryMaxWindow {
					return nil, fmt.Errorf("args_invalid: window must be between 1 and %d", logSummaryMaxWindow)
				}
				q.Set("window", fmt.Sprint(*a.Window))
			}
			out, err := r.call(ctx, "GET", withQuery("/v1/logs/summary", q), nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) logsErrorsTool() tool.Tool {
	return tool.Tool{
		Name: "logs.errors", Title: "日志错误聚合", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "按指纹聚合一个日志源末尾窗口内的错误/告警行（GET /v1/logs/errors?source=&lines=），默认 100 行、上限 2000 行。",
		Schema: json.RawMessage(logLinesSchema),
		Call: r.run("logs", "logs.errors", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a logsSourceLinesArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			src, err := logSourceArg(a.Source)
			if err != nil {
				return nil, err
			}
			lines, err := logLinesValue(a.Lines)
			if err != nil {
				return nil, err
			}
			q := url.Values{"source": {src}, "lines": {fmt.Sprint(lines)}}
			out, err := r.call(ctx, "GET", withQuery("/v1/logs/errors", q), nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) logsAuditTool() tool.Tool {
	return tool.Tool{
		Name: "logs.audit", Title: "查询审计链", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "分页读取节点的审计哈希链（GET /v1/logs/audit?event=&page=&size=），size 上限 200。",
		Schema: json.RawMessage(logAuditSchema),
		Call: r.run("logs", "logs.audit", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a logsAuditArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			q := url.Values{}
			if event := strings.TrimSpace(a.Event); event != "" {
				q.Set("event", event)
			}
			if a.Page != nil {
				if *a.Page < 1 {
					return nil, fmt.Errorf("args_invalid: page must be >= 1")
				}
				q.Set("page", fmt.Sprint(*a.Page))
			}
			if a.Size != nil {
				if *a.Size < 1 || *a.Size > logAuditMaxSize {
					return nil, fmt.Errorf("args_invalid: size must be between 1 and %d", logAuditMaxSize)
				}
				q.Set("size", fmt.Sprint(*a.Size))
			}
			out, err := r.call(ctx, "GET", withQuery("/v1/logs/audit", q), nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) logsLifecycleGetTool() tool.Tool {
	return r.logsEmptyReadTool("logs.lifecycle.get", "读取日志轮转策略",
		"读取日志轮转/压缩/清理策略与最近运行状态（GET /v1/logs/lifecycle）。",
		"/v1/logs/lifecycle")
}

// checkLifecyclePolicy mirrors the agent's NormalizeLogLifecycle ranges so an
// invalid policy is refused before an approval card is shown.
func checkLifecyclePolicy(p *logLifecyclePolicy) error {
	if p.MaxSizeMB < 1 || p.MaxSizeMB > 1024 {
		return fmt.Errorf("args_invalid: max_size_mb must be between 1 and 1024")
	}
	if p.MaxAgeDays < 1 || p.MaxAgeDays > 3650 {
		return fmt.Errorf("args_invalid: max_age_days must be between 1 and 3650")
	}
	if p.KeepFiles < 1 || p.KeepFiles > 100 {
		return fmt.Errorf("args_invalid: keep_files must be between 1 and 100")
	}
	p.Schedule = strings.ToLower(strings.TrimSpace(p.Schedule))
	switch p.Schedule {
	case "", "hourly", "daily":
	default:
		return fmt.Errorf("args_invalid: schedule must be hourly or daily")
	}
	if len(p.Dirs) > logLifecycleDirsMax {
		return fmt.Errorf("args_invalid: dirs must contain at most %d entries", logLifecycleDirsMax)
	}
	for _, raw := range p.Dirs {
		dir := strings.TrimSpace(raw)
		if dir == "" || !strings.HasPrefix(dir, "/") || hasControl(dir) {
			return fmt.Errorf("args_invalid: dirs entries must be absolute paths without control characters")
		}
	}
	return nil
}

func (r *Runner) logsLifecycleWriteTool() tool.Tool {
	return tool.Tool{
		Name: "logs.lifecycle.write", Title: "修改日志轮转策略", Risk: tool.RiskWrite,
		Desc:   "整体替换日志轮转/压缩/清理策略（PUT /v1/logs/lifecycle）。这是完整策略对象，不是局部补丁。",
		Schema: json.RawMessage(logLifecycleSchema),
		Call: r.run("logs", "logs.lifecycle.write", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p logLifecyclePolicy
			if err := decodeArgs(raw, &p); err != nil {
				return nil, argsErr(err)
			}
			if err := checkLifecyclePolicy(&p); err != nil {
				return nil, err
			}
			out, err := r.call(ctx, "PUT", "/v1/logs/lifecycle", p,
				approval("logs.lifecycle.write", "write"), timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) logsLifecycleRunTool() tool.Tool {
	return r.logsEmptyWriteTool("logs.lifecycle.run", "立即执行日志轮转",
		"立即执行一次日志轮转/压缩/清理（POST /v1/logs/lifecycle/run），返回本次报告。",
		"/v1/logs/lifecycle/run", "logs.lifecycle.run")
}

func (r *Runner) logsPanelBackupsTool() tool.Tool {
	return r.logsEmptyReadTool("logs.panel_backups.list", "列面板自备份",
		"读取面板自备份概览（GET /v1/logs/panel-backups）：最近备份、保留策略与容量。",
		"/v1/logs/panel-backups")
}

func (r *Runner) logsPanelBackupRunTool() tool.Tool {
	return r.logsEmptyWriteTool("logs.panel_backup.run", "运行面板自备份",
		"立即生成一份面板自备份（POST /v1/logs/panel-backups/run）。不包含恢复操作。",
		"/v1/logs/panel-backups/run", "logs.panel_backup.run")
}
