package exec

// P1 file metadata and single-path tools: search, stat, properties, touch,
// chmod, chown and single-entry trash purge. Every path argument is validated
// as an absolute path here and declared in PathParams so invoke/loop confine
// it to $managed before the call reaches the agent; the agent policy remains
// the final gate. The purge tool carries no path and refuses an empty id,
// because the agent route treats an empty id as "clear the whole trash".

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"saopanel/pkg/tool"
)

const (
	// maxFileSearchLimit matches agentcore fileListMaxLimit; a larger limit is
	// clamped by the agent, so the tool rejects it instead of hiding the drift.
	maxFileSearchLimit = 1000
	// maxFileSearchQuery bounds the base-name needle the agent walks with.
	maxFileSearchQuery = 256
	// maxTrashIDBytes matches the agent's trash id shape.
	maxTrashIDBytes = 128
)

type fileSearchArgs struct {
	Root  string `json:"root"`
	Query string `json:"query"`
	Limit int    `json:"limit,omitempty"`
}

type fileTouchArgs struct {
	Path string `json:"path"`
}

type fileChmodArgs struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
}

type fileChownArgs struct {
	Path  string `json:"path"`
	User  string `json:"user,omitempty"`
	Group string `json:"group,omitempty"`
}

type fileTrashPurgeArgs struct {
	ID string `json:"id"`
}

func (r *Runner) filesSearchTool() tool.Tool {
	return tool.Tool{
		Name: "files.search", Title: "搜索文件名", Risk: tool.RiskRead, Idempotent: true,
		PathParams: []string{"root"},
		Desc:       "在节点上的目录内按文件名子串搜索（GET /v1/files/search，不区分大小写、递归，受策略过滤）。root 为起始绝对路径。",
		Schema: json.RawMessage(`{"type":"object","required":["root","query"],"properties":{
			"root":{"type":"string","description":"搜索起始目录的绝对路径"},
			"query":{"type":"string","description":"文件名关键词（非空，最大 256 字节）"},
			"limit":{"type":"integer","description":"最多返回条数（1-1000，默认由节点决定）"}}}`),
		Call: r.run("files", "files.search", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a fileSearchArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			root, err := absPath("root", a.Root, true)
			if err != nil {
				return nil, err
			}
			query := strings.TrimSpace(a.Query)
			if query == "" {
				return nil, fmt.Errorf("args_invalid: query is required")
			}
			if len(query) > maxFileSearchQuery || strings.ContainsRune(query, 0) {
				return nil, fmt.Errorf("args_invalid: query is too long or invalid")
			}
			if a.Limit < 0 || a.Limit > maxFileSearchLimit {
				return nil, fmt.Errorf("args_invalid: limit must be between 1 and %d", maxFileSearchLimit)
			}
			q := "root=" + url.QueryEscape(root) + "&q=" + url.QueryEscape(query)
			if a.Limit > 0 {
				q += fmt.Sprintf("&limit=%d", a.Limit)
			}
			out, err := r.call(ctx, http.MethodGet, "/v1/files/search?"+q, nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) filesStatTool() tool.Tool {
	return tool.Tool{
		Name: "files.stat", Title: "查看文件状态", Risk: tool.RiskRead, Idempotent: true,
		PathParams: []string{"path"},
		Desc:       "读取节点上路径的元数据（GET /v1/files/stat?path=）：大小、mode/perm、修改时间、属主 id 与文件 etag。",
		Schema: json.RawMessage(`{"type":"object","required":["path"],"properties":{
			"path":{"type":"string","description":"节点上的绝对路径"}}}`),
		Call: r.run("files", "files.stat", func(ctx context.Context, raw json.RawMessage) (any, error) {
			return r.filePathRead(ctx, raw, "/v1/files/stat")
		}),
	}
}

func (r *Runner) filesPropertiesTool() tool.Tool {
	return tool.Tool{
		Name: "files.properties", Title: "查看文件属性", Risk: tool.RiskRead, Idempotent: true,
		PathParams: []string{"path"},
		Desc:       "读取节点上路径的完整属性（GET /v1/files/properties?path=）：类型、属主/属组名、可读写执行标记与链接目标。",
		Schema: json.RawMessage(`{"type":"object","required":["path"],"properties":{
			"path":{"type":"string","description":"节点上的绝对路径"}}}`),
		Call: r.run("files", "files.properties", func(ctx context.Context, raw json.RawMessage) (any, error) {
			return r.filePathRead(ctx, raw, "/v1/files/properties")
		}),
	}
}

// filePathRead is the shared read handler for stat and properties.
func (r *Runner) filePathRead(ctx context.Context, raw json.RawMessage, route string) (any, error) {
	var a fileReadArgs
	if err := decodeArgs(raw, &a); err != nil {
		return nil, argsErr(err)
	}
	p, err := absPath("path", a.Path, true)
	if err != nil {
		return nil, err
	}
	out, err := r.call(ctx, http.MethodGet, route+"?path="+url.QueryEscape(p), nil, nil, timeMinute)
	if err != nil {
		return nil, err
	}
	return dataObject(out), nil
}

func (r *Runner) filesTouchTool() tool.Tool {
	return tool.Tool{
		Name: "files.touch", Title: "创建空文件", Risk: tool.RiskWrite,
		PathParams: []string{"path"},
		Desc:       "在节点上创建一个空文件（POST /v1/files/touch）；已存在的路径返回 path_exists，不会清空内容。",
		Schema: json.RawMessage(`{"type":"object","required":["path"],"properties":{
			"path":{"type":"string","description":"要创建的文件绝对路径"}}}`),
		Call: r.run("files", "files.touch", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a fileTouchArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			p, err := absPath("path", a.Path, true)
			if err != nil {
				return nil, err
			}
			out, err := r.call(ctx, http.MethodPost, "/v1/files/touch",
				map[string]string{"path": p}, approval("files.touch", "write"), timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) filesChmodTool() tool.Tool {
	return tool.Tool{
		Name: "files.chmod", Title: "修改权限", Risk: tool.RiskWrite,
		PathParams: []string{"path"},
		Desc:       "修改节点上文件或目录的权限位（POST /v1/files/chmod）。mode 为 3-4 位八进制字符串，如 \"0644\" 或 \"755\"。",
		Schema: json.RawMessage(`{"type":"object","required":["path","mode"],"properties":{
			"path":{"type":"string","description":"目标文件或目录的绝对路径"},
			"mode":{"type":"string","description":"3-4 位八进制权限，如 0644 / 755"}}}`),
		Call: r.run("files", "files.chmod", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a fileChmodArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			p, err := absPath("path", a.Path, true)
			if err != nil {
				return nil, err
			}
			mode, err := fileModeArg(a.Mode)
			if err != nil {
				return nil, err
			}
			out, err := r.call(ctx, http.MethodPost, "/v1/files/chmod",
				map[string]string{"path": p, "mode": mode},
				approval("files.chmod", "write"), timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

// fileModeArg accepts 3-4 octal digits, matching the agent's parseFileMode
// subset for chmod (setuid/setgid/sticky included in the four-digit form).
func fileModeArg(raw string) (string, error) {
	mode := strings.TrimSpace(raw)
	if len(mode) < 3 || len(mode) > 4 {
		return "", fmt.Errorf("args_invalid: mode must be 3 or 4 octal digits")
	}
	for i := 0; i < len(mode); i++ {
		if mode[i] < '0' || mode[i] > '7' {
			return "", fmt.Errorf("args_invalid: mode must be 3 or 4 octal digits")
		}
	}
	return mode, nil
}

func (r *Runner) filesChownTool() tool.Tool {
	return tool.Tool{
		Name: "files.chown", Title: "修改属主/属组", Risk: tool.RiskWrite,
		PathParams: []string{"path"},
		Desc:       "修改节点上文件或目录的属主和/或属组（POST /v1/files/chown）。user/group 至少提供一个非空；账号名在节点上解析。",
		Schema: json.RawMessage(`{"type":"object","required":["path"],"properties":{
			"path":{"type":"string","description":"目标文件或目录的绝对路径"},
			"user":{"type":"string","description":"属主用户名"},
			"group":{"type":"string","description":"属组名"}}}`),
		Call: r.run("files", "files.chown", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a fileChownArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			p, err := absPath("path", a.Path, true)
			if err != nil {
				return nil, err
			}
			user, err := cleanAccountArg("user", a.User)
			if err != nil {
				return nil, err
			}
			group, err := cleanAccountArg("group", a.Group)
			if err != nil {
				return nil, err
			}
			if user == "" && group == "" {
				return nil, fmt.Errorf("args_invalid: user or group is required")
			}
			out, err := r.call(ctx, http.MethodPost, "/v1/files/chown",
				map[string]string{"path": p, "user": user, "group": group},
				approval("files.chown", "write"), timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func cleanAccountArg(field, raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil
	}
	if len(v) > 128 || strings.ContainsAny(v, "/\\: \t\r\n\x00") {
		return "", fmt.Errorf("args_invalid: %s contains invalid characters", field)
	}
	return v, nil
}

func (r *Runner) filesTrashPurgeTool() tool.Tool {
	return tool.Tool{
		Name: "files.trash.purge", Title: "彻底删除回收站条目", Risk: tool.RiskDestructive,
		Desc: "永久删除回收站中的单个条目（POST /v1/files/trash/purge），不可恢复。id 必填且非空；" +
			"空 id 在节点上会清空整个回收站，因此这里拒绝空值。先用 files.trash.list 查看 trash_id。",
		Schema: json.RawMessage(`{"type":"object","required":["id"],"properties":{
			"id":{"type":"string","description":"回收站条目 trash_id（非空，最大 128 字节）"}}}`),
		Call: r.run("files", "files.trash.purge", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a fileTrashPurgeArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			id := strings.TrimSpace(a.ID)
			if id == "" {
				return nil, fmt.Errorf("args_invalid: id is required")
			}
			if len(id) > maxTrashIDBytes || hasTrashIDInjection(id) {
				return nil, fmt.Errorf("args_invalid: id contains invalid characters or is too long")
			}
			out, err := r.call(ctx, http.MethodPost, "/v1/files/trash/purge",
				map[string]string{"id": id}, approval("files.trash.purge", "write"), timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func hasTrashIDInjection(id string) bool {
	return strings.ContainsAny(id, "/\\?#% \t\r\n\x00")
}
