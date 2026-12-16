package exec

// Scheduled-task skills over the agent's /v1/cron routes.
import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"saopanel/pkg/tool"
	"strings"
)

const (
	cronTaskIDMaxLen = 64
	cronRunsLimitMax = 200
)

type cronTaskFields struct {
	Name       string          `json:"name,omitempty"`
	Expr       string          `json:"expr"`
	Command    string          `json:"command,omitempty"`
	Backend    string          `json:"backend,omitempty"`
	Overlap    string          `json:"overlap,omitempty"`
	TimeoutSec int             `json:"timeout_sec,omitempty"`
	Enabled    bool            `json:"enabled,omitempty"`
	Type       string          `json:"type,omitempty"`
	Params     *cronTaskParams `json:"params,omitempty"`
	CatchUp    bool            `json:"catch_up,omitempty"`
	RunAs      string          `json:"run_as,omitempty"`
	Confirm    string          `json:"confirm,omitempty"`
}
type cronTaskParams struct {
	AppID          string            `json:"app_id,omitempty"`
	ServerID       string            `json:"server_id,omitempty"`
	DatabaseID     string            `json:"database_id,omitempty"`
	Source         string            `json:"source,omitempty"`
	Dest           string            `json:"dest,omitempty"`
	Keep           int               `json:"keep,omitempty"`
	Prefix         string            `json:"prefix,omitempty"`
	URL            string            `json:"url,omitempty"`
	Method         string            `json:"method,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
	Body           string            `json:"body,omitempty"`
	ExpectStatus   int               `json:"expect_status,omitempty"`
	ExpectContains string            `json:"expect_contains,omitempty"`
	AllowPrivate   bool              `json:"allow_private,omitempty"`
	Path           string            `json:"path,omitempty"`
	Pattern        string            `json:"pattern,omitempty"`
	OlderThanDays  int               `json:"older_than_days,omitempty"`
	Recursive      bool              `json:"recursive,omitempty"`
	DryRun         bool              `json:"dry_run,omitempty"`
}
type cronCreateArgs struct {
	ID string `json:"id,omitempty"`
	cronTaskFields
}
type cronUpdateArgs struct {
	ID              string `json:"id"`
	ExpectedVersion *int   `json:"expected_version,omitempty"`
	cronTaskFields
}
type cronTaskBody struct {
	ID              string `json:"id,omitempty"`
	ExpectedVersion *int   `json:"expected_version,omitempty"`
	cronTaskFields
}
type cronIDArgs struct {
	ID              string `json:"id"`
	ExpectedVersion *int   `json:"expected_version,omitempty"`
}
type cronRunArgs struct {
	ID      string `json:"id"`
	Confirm string `json:"confirm,omitempty"`
}
type cronRunsArgs struct {
	Task   string `json:"task,omitempty"`
	TaskID string `json:"task_id,omitempty"`
	Limit  *int   `json:"limit,omitempty"`
}

const cronTaskProps = `"id":{"type":"string","description":"任务 id，最多 64 字节；省略时节点生成"},"name":{"type":"string"},"expr":{"type":"string","description":"cron 表达式，如 0 3 * * *"},"command":{"type":"string","description":"shell 类型的命令"},"backend":{"type":"string","enum":["internal","system"]},"overlap":{"type":"string","enum":["skip","allow"]},"timeout_sec":{"type":"integer","minimum":1},"enabled":{"type":"boolean"},"type":{"type":"string","enum":["shell","backup","url","log","database_backup"],"description":"默认 shell"},"params":{"type":"object","description":"非 shell 任务的类型参数","properties":{"app_id":{"type":"string"},"server_id":{"type":"string"},"database_id":{"type":"string"},"source":{"type":"string"},"dest":{"type":"string"},"keep":{"type":"integer","minimum":1,"maximum":30},"prefix":{"type":"string"},"url":{"type":"string"},"method":{"type":"string","enum":["GET","HEAD","POST"]},"headers":{"type":"object","additionalProperties":{"type":"string"}},"body":{"type":"string"},"expect_status":{"type":"integer","minimum":100,"maximum":599},"expect_contains":{"type":"string"},"allow_private":{"type":"boolean"},"path":{"type":"string"},"pattern":{"type":"string"},"older_than_days":{"type":"integer","minimum":1,"maximum":3650},"recursive":{"type":"boolean"},"dry_run":{"type":"boolean"}}},"catch_up":{"type":"boolean"},"run_as":{"type":"string","enum":["saopanel","root"]},"confirm":{"type":"string","description":"run_as=root 时必须等于 name"}`

var cronCreateSchema = `{"type":"object","required":["expr"],"properties":{` + cronTaskProps + `}}`
var cronUpdateSchema = `{"type":"object","required":["id","expr"],"properties":{` + cronTaskProps + `,"expected_version":{"type":"integer","minimum":1,"description":"任务当前 version（先用 cron.get 读取）；省略时由节点返回 428"}}}`

const cronIDOnlySchema = `{"type":"object","required":["id"],"properties":{"id":{"type":"string","description":"任务 id"}}}`
const cronIDVersionSchema = `{"type":"object","required":["id"],"properties":{"id":{"type":"string","description":"任务 id"},"expected_version":{"type":"integer","minimum":1,"description":"任务当前 version（先用 cron.get 读取），用于生成 If-Match"}}}`
const cronRunSchema = `{"type":"object","required":["id"],"properties":{"id":{"type":"string","description":"任务 id"},"confirm":{"type":"string","description":"run_as=root 的任务必须传任务 name 作为确认"}}}`
const cronRunsSchema = `{"type":"object","properties":{"task":{"type":"string","description":"按任务 id 过滤"},"task_id":{"type":"string","description":"task 的别名"},"limit":{"type":"integer","minimum":1,"maximum":200,"description":"最多返回多少条，默认 50"}}}`

func (r *Runner) cronTools() []tool.Tool {
	return []tool.Tool{
		r.cronListTool(), r.cronGetTool(), r.cronCreateTool(), r.cronUpdateTool(),
		r.cronDeleteTool(), r.cronEnableTool(), r.cronDisableTool(), r.cronRunTool(),
		r.cronRunsTool(),
	}
}

// cronTaskID is the agent's id contract (cronrepo.validID): at most 64 bytes,
// no whitespace, slash, backslash or quote; dot segments are refused too.
func cronTaskID(v string) (string, error) {
	if v == "" {
		return "", fmt.Errorf("args_invalid: id is required")
	}
	if len(v) > cronTaskIDMaxLen {
		return "", fmt.Errorf("args_invalid: id is longer than %d bytes", cronTaskIDMaxLen)
	}
	if v == "." || v == ".." {
		return "", fmt.Errorf("args_invalid: id must not be a dot segment")
	}
	if hasControl(v) || strings.ContainsAny(v, " /\\\"") {
		return "", fmt.Errorf("args_invalid: id contains a space, slash, quote or control character")
	}
	return v, nil
}
func cronEnum(field, value string, allowed ...string) error {
	if value == "" {
		return nil
	}
	for _, a := range allowed {
		if value == a {
			return nil
		}
	}
	return fmt.Errorf("args_invalid: %s must be %s", field, strings.Join(allowed, ", "))
}
func validateCronPayload(f *cronTaskFields) error {
	if f.Type == "shell" {
		if strings.TrimSpace(f.Command) == "" {
			return fmt.Errorf("args_invalid: command is required for a shell task")
		}
		return nil
	}
	if f.Params == nil {
		return fmt.Errorf("args_invalid: params is required for type %s", f.Type)
	}
	switch f.Type {
	case "backup":
		if strings.TrimSpace(f.Params.Source) == "" || strings.TrimSpace(f.Params.Dest) == "" {
			return fmt.Errorf("args_invalid: params.source and params.dest are required for a backup task")
		}
	case "url":
		if strings.TrimSpace(f.Params.URL) == "" {
			return fmt.Errorf("args_invalid: params.url is required for a url task")
		}
	case "log":
		if strings.TrimSpace(f.Params.Path) == "" || strings.TrimSpace(f.Params.Pattern) == "" {
			return fmt.Errorf("args_invalid: params.path and params.pattern are required for a log task")
		}
	case "database_backup":
		if strings.TrimSpace(f.Params.AppID) == "" && strings.TrimSpace(f.Params.ServerID) == "" &&
			strings.TrimSpace(f.Params.DatabaseID) == "" {
			return fmt.Errorf("args_invalid: one of params.app_id, params.server_id or params.database_id is required")
		}
	}
	return nil
}
func normalizeCronFields(f *cronTaskFields) error {
	f.Expr = strings.TrimSpace(f.Expr)
	if f.Expr == "" {
		return fmt.Errorf("args_invalid: expr is required")
	}
	f.Type = strings.TrimSpace(f.Type)
	if f.Type == "" {
		f.Type = "shell"
	}
	if err := cronEnum("type", f.Type, "shell", "backup", "url", "log", "database_backup"); err != nil {
		return err
	}
	f.Backend = strings.TrimSpace(f.Backend)
	if err := cronEnum("backend", f.Backend, "internal", "system"); err != nil {
		return err
	}
	f.Overlap = strings.TrimSpace(f.Overlap)
	if err := cronEnum("overlap", f.Overlap, "skip", "allow"); err != nil {
		return err
	}
	f.RunAs = strings.TrimSpace(f.RunAs)
	if err := cronEnum("run_as", f.RunAs, "saopanel", "root"); err != nil {
		return err
	}
	if f.TimeoutSec < 0 {
		return fmt.Errorf("args_invalid: timeout_sec must be >= 0")
	}
	if err := validateCronPayload(f); err != nil {
		return err
	}
	if f.RunAs == "root" &&
		(strings.TrimSpace(f.Name) == "" || strings.TrimSpace(f.Confirm) != strings.TrimSpace(f.Name)) {
		return fmt.Errorf("args_invalid: a root task must set name and confirm equal to name")
	}
	return nil
}
func cronIfMatch(id string, version *int) (http.Header, error) {
	if version == nil {
		return nil, nil
	}
	if *version < 1 {
		return nil, fmt.Errorf("args_invalid: expected_version must be >= 1")
	}
	return http.Header{"If-Match": {fmt.Sprintf(`"cron:%s:%d"`, id, *version)}}, nil
}

// cronVersionedWrite handles delete/enable/disable: decode {id,expected_version},
// build If-Match when the version is supplied, and send the request.
func (r *Runner) cronVersionedWrite(ctx context.Context, raw json.RawMessage,
	method, action, toolID string, body any) (any, error) {
	var a cronIDArgs
	if err := decodeArgs(raw, &a); err != nil {
		return nil, argsErr(err)
	}
	id, err := cronTaskID(a.ID)
	if err != nil {
		return nil, err
	}
	hdr, err := cronIfMatch(id, a.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	path := "/v1/cron/tasks/" + url.PathEscape(id)
	if action != "" {
		path += "/" + action
	}
	out, err := r.callWithHeader(ctx, method, path, body, approval(toolID, "write"), timeMinute, hdr)
	if err != nil {
		return nil, err
	}
	return dataObject(out), nil
}
func (r *Runner) cronListTool() tool.Tool {
	return tool.Tool{Name: "cron.list", Title: "列出计划任务", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "列出节点全部计划任务（GET /v1/cron/tasks），含 version/etag，修改前先读取。",
		Schema: json.RawMessage(`{"type":"object","properties":{}}`),
		Call: r.run("cron", "cron.list", func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := decodeArgs(raw, &struct{}{}); err != nil {
				return nil, argsErr(err)
			}
			out, err := r.call(ctx, "GET", "/v1/cron/tasks", nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		})}
}
func (r *Runner) cronGetTool() tool.Tool {
	return tool.Tool{Name: "cron.get", Title: "读取计划任务", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "读取一个计划任务的完整定义、version 与 etag（GET /v1/cron/tasks/{id}）。",
		Schema: json.RawMessage(cronIDOnlySchema),
		Call: r.run("cron", "cron.get", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				ID string `json:"id"`
			}
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			id, err := cronTaskID(a.ID)
			if err != nil {
				return nil, err
			}
			out, err := r.call(ctx, "GET", "/v1/cron/tasks/"+url.PathEscape(id), nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		})}
}
func (r *Runner) cronCreateTool() tool.Tool {
	return tool.Tool{Name: "cron.create", Title: "创建计划任务", Risk: tool.RiskWrite,
		Desc:   "创建一个计划任务（POST /v1/cron/tasks）。type 支持 shell/backup/url/log/database_backup；shell 用 command，其它类型用 params。run_as=root 时 confirm 必须等于 name。",
		Schema: json.RawMessage(cronCreateSchema),
		Call: r.run("cron", "cron.create", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a cronCreateArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			if strings.TrimSpace(a.ID) != "" {
				id, err := cronTaskID(strings.TrimSpace(a.ID))
				if err != nil {
					return nil, err
				}
				a.ID = id
			}
			if err := normalizeCronFields(&a.cronTaskFields); err != nil {
				return nil, err
			}
			body := cronTaskBody{ID: a.ID, cronTaskFields: a.cronTaskFields}
			out, err := r.call(ctx, "POST", "/v1/cron/tasks", body, approval("cron.write", "write"), timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		})}
}
func (r *Runner) cronUpdateTool() tool.Tool {
	return tool.Tool{Name: "cron.update", Title: "更新计划任务", Risk: tool.RiskWrite,
		Desc:   "整体替换一个计划任务（PUT /v1/cron/tasks/{id}）。这是完整定义；expected_version 取 cron.get 的 version，省略时节点返回 428。",
		Schema: json.RawMessage(cronUpdateSchema),
		Call: r.run("cron", "cron.update", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a cronUpdateArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			id, err := cronTaskID(a.ID)
			if err != nil {
				return nil, err
			}
			if err := normalizeCronFields(&a.cronTaskFields); err != nil {
				return nil, err
			}
			if a.ExpectedVersion != nil && *a.ExpectedVersion < 1 {
				return nil, fmt.Errorf("args_invalid: expected_version must be >= 1")
			}
			body := cronTaskBody{ID: id, ExpectedVersion: a.ExpectedVersion, cronTaskFields: a.cronTaskFields}
			out, err := r.call(ctx, "PUT", "/v1/cron/tasks/"+url.PathEscape(id), body,
				approval("cron.write", "write"), timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		})}
}
func (r *Runner) cronDeleteTool() tool.Tool {
	return tool.Tool{Name: "cron.delete", Title: "删除计划任务", Risk: tool.RiskWrite,
		Desc:   "删除一个计划任务（DELETE /v1/cron/tasks/{id}）。需带 expected_version（cron.get 的 version）生成 If-Match。",
		Schema: json.RawMessage(cronIDVersionSchema),
		Call: r.run("cron", "cron.delete", func(ctx context.Context, raw json.RawMessage) (any, error) {
			return r.cronVersionedWrite(ctx, raw, "DELETE", "", "cron.write", nil)
		})}
}
func (r *Runner) cronToggleTool(enable bool) tool.Tool {
	name, title, action := "cron.enable", "启用计划任务", "enable"
	if !enable {
		name, title, action = "cron.disable", "停用计划任务", "disable"
	}
	return tool.Tool{Name: name, Title: title, Risk: tool.RiskWrite,
		Desc:   "切换计划任务启用状态（POST /v1/cron/tasks/{id}/" + action + "）。需带 expected_version（cron.get 的 version）生成 If-Match。",
		Schema: json.RawMessage(cronIDVersionSchema),
		Call: r.run("cron", name, func(ctx context.Context, raw json.RawMessage) (any, error) {
			return r.cronVersionedWrite(ctx, raw, "POST", action, "cron.write", map[string]any{})
		})}
}
func (r *Runner) cronEnableTool() tool.Tool  { return r.cronToggleTool(true) }
func (r *Runner) cronDisableTool() tool.Tool { return r.cronToggleTool(false) }
func (r *Runner) cronRunTool() tool.Tool {
	return tool.Tool{Name: "cron.run", Title: "立即运行计划任务", Risk: tool.RiskWrite,
		Desc:   "立即排队执行一次计划任务（POST /v1/cron/tasks/{id}/run，返回 job_id）。",
		Schema: json.RawMessage(cronRunSchema),
		Call: r.run("cron", "cron.run", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a cronRunArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			id, err := cronTaskID(a.ID)
			if err != nil {
				return nil, err
			}
			path := "/v1/cron/tasks/" + url.PathEscape(id) + "/run"
			if confirm := strings.TrimSpace(a.Confirm); confirm != "" {
				path += "?confirm=" + url.QueryEscape(confirm)
			}
			out, err := r.call(ctx, "POST", path, map[string]any{}, approval("cron.run", "write"), timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		})}
}
func (r *Runner) cronRunsTool() tool.Tool {
	return tool.Tool{Name: "cron.runs", Title: "查询计划任务运行历史", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "查询计划任务运行历史（GET /v1/cron/runs?task=&limit=），limit 1..200。",
		Schema: json.RawMessage(cronRunsSchema),
		Call: r.run("cron", "cron.runs", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a cronRunsArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			taskID := strings.TrimSpace(a.Task)
			if taskID == "" {
				taskID = strings.TrimSpace(a.TaskID)
			} else if a.TaskID != "" && strings.TrimSpace(a.TaskID) != taskID {
				return nil, fmt.Errorf("args_invalid: task and task_id differ")
			}
			q := url.Values{}
			if taskID != "" {
				q.Set("task", taskID)
			}
			if a.Limit != nil {
				if *a.Limit < 1 || *a.Limit > cronRunsLimitMax {
					return nil, fmt.Errorf("args_invalid: limit must be between 1 and %d", cronRunsLimitMax)
				}
				q.Set("limit", fmt.Sprint(*a.Limit))
			}
			out, err := r.call(ctx, "GET", withQuery("/v1/cron/runs", q), nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		})}
}
