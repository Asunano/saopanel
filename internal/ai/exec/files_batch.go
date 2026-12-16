package exec

// P1 batch file tools: rename, copy, move, delete-to-trash, permanent delete
// and the single-entry trash purge's destructive sibling lives in files_meta.go.
// Each path list is bounded by the agent's maxBatchPaths (500), every path is
// validated here and declared in PathParams so invoke/loop hold the whole call
// inside $managed before it reaches the agent. Batches carry no precondition
// headers: the agent routes overwrite only with an explicit conflict choice.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"saopanel/pkg/tool"
)

// maxFileBatchPaths matches agentcore maxBatchPaths (api_files_transfer.go).
const maxFileBatchPaths = 500

type fileRenameItem struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

type fileRenameBatchArgs struct {
	Items []fileRenameItem `json:"items"`
}

type fileBatchTransferArgs struct {
	Paths    []string `json:"paths"`
	Dest     string   `json:"dest"`
	Conflict string   `json:"conflict,omitempty"`
}

type fileDeleteBatchArgs struct {
	Paths []string `json:"paths"`
}

type fileDeletePermanentArgs struct {
	Paths   []string `json:"paths"`
	Confirm string   `json:"confirm"`
}

func (r *Runner) filesRenameBatchTool() tool.Tool {
	return tool.Tool{
		Name: "files.rename.batch", Title: "批量重命名", Risk: tool.RiskWrite,
		PathParams: []string{"items[].path"},
		Desc: "在一个批次里重命名多个文件或目录（POST /v1/files/rename，body {items:[{path,name}]}）。" +
			"每个 name 只是新文件名（不含 /），在原目录内改名；结果按项返回成功/失败。",
		Schema: json.RawMessage(`{"type":"object","required":["items"],"properties":{
			"items":{"type":"array","minItems":1,"maxItems":500,"items":{
				"type":"object","required":["path","name"],"properties":{
					"path":{"type":"string","description":"要重命名的绝对路径"},
					"name":{"type":"string","description":"新文件名（单个路径段，不含 /）"}}}}}}`),
		Call: r.run("files", "files.rename.batch", func(ctx context.Context, raw json.RawMessage) (any, error) {
			return r.runRenameBatch(ctx, raw)
		}),
	}
}

func (r *Runner) runRenameBatch(ctx context.Context, raw json.RawMessage) (any, error) {
	var a fileRenameBatchArgs
	if err := decodeArgs(raw, &a); err != nil {
		return nil, argsErr(err)
	}
	if len(a.Items) == 0 || len(a.Items) > maxFileBatchPaths {
		return nil, fmt.Errorf("args_invalid: items must contain 1-%d entries", maxFileBatchPaths)
	}
	items := make([]fileRenameItem, 0, len(a.Items))
	for i, it := range a.Items {
		p, err := absPath(fmt.Sprintf("items[%d].path", i), it.Path, true)
		if err != nil {
			return nil, err
		}
		name, err := renameNameArg(it.Name)
		if err != nil {
			return nil, err
		}
		items = append(items, fileRenameItem{Path: p, Name: name})
	}
	out, err := r.call(ctx, http.MethodPost, "/v1/files/rename",
		map[string]any{"items": items}, approval("files.rename", "write"), timeMinute)
	if err != nil {
		return nil, err
	}
	return dataObject(out), nil
}

func renameNameArg(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return "", fmt.Errorf("args_invalid: name must be one path component")
	}
	return name, nil
}

func (r *Runner) filesCopyBatchTool() tool.Tool {
	return tool.Tool{
		Name: "files.copy.batch", Title: "批量复制", Risk: tool.RiskWrite,
		PathParams: []string{"paths", "dest"},
		Desc: "把多个文件/目录复制到一个已存在的目标目录（POST /v1/files/copy，body {paths,dest,conflict?}）。" +
			"dest 必须是已存在的目录，不会自动创建；conflict 控制同名冲突（默认 error）。",
		Schema: json.RawMessage(`{"type":"object","required":["paths","dest"],"properties":{
			"paths":{"type":"array","minItems":1,"maxItems":500,"items":{"type":"string"},"description":"要复制的绝对路径"},
			"dest":{"type":"string","description":"目标目录的绝对路径（必须已存在）"},
			"conflict":{"type":"string","enum":["error","skip","overwrite","rename"],"description":"同名冲突策略"}}}`),
		Call: r.run("files", "files.copy.batch", func(ctx context.Context, raw json.RawMessage) (any, error) {
			return r.runBatchTransfer(ctx, raw, "/v1/files/copy", "files.copy")
		}),
	}
}

func (r *Runner) filesMoveBatchTool() tool.Tool {
	return tool.Tool{
		Name: "files.move.batch", Title: "批量移动", Risk: tool.RiskWrite,
		PathParams: []string{"paths", "dest"},
		Desc: "把多个文件/目录移动到一个已存在的目标目录（POST /v1/files/move，body {paths,dest,conflict?}）。" +
			"dest 必须是已存在的目录，不会自动创建；conflict 控制同名冲突（默认 error）。",
		Schema: json.RawMessage(`{"type":"object","required":["paths","dest"],"properties":{
			"paths":{"type":"array","minItems":1,"maxItems":500,"items":{"type":"string"},"description":"要移动的绝对路径"},
			"dest":{"type":"string","description":"目标目录的绝对路径（必须已存在）"},
			"conflict":{"type":"string","enum":["error","skip","overwrite","rename"],"description":"同名冲突策略"}}}`),
		Call: r.run("files", "files.move.batch", func(ctx context.Context, raw json.RawMessage) (any, error) {
			return r.runBatchTransfer(ctx, raw, "/v1/files/move", "files.move")
		}),
	}
}

func (r *Runner) runBatchTransfer(ctx context.Context, raw json.RawMessage,
	route, toolName string) (any, error) {
	var a fileBatchTransferArgs
	if err := decodeArgs(raw, &a); err != nil {
		return nil, argsErr(err)
	}
	paths, err := batchPathsArg("paths", a.Paths)
	if err != nil {
		return nil, err
	}
	dest, err := absPath("dest", a.Dest, true)
	if err != nil {
		return nil, err
	}
	conflict, err := batchConflictArg(a.Conflict)
	if err != nil {
		return nil, err
	}
	body := map[string]any{"paths": paths, "dest": dest}
	if conflict != "" {
		body["conflict"] = conflict
	}
	out, err := r.call(ctx, http.MethodPost, route, body, approval(toolName, "write"), timeMinute)
	if err != nil {
		return nil, err
	}
	return dataObject(out), nil
}

func batchPathsArg(field string, raw []string) ([]string, error) {
	if len(raw) == 0 || len(raw) > maxFileBatchPaths {
		return nil, fmt.Errorf("args_invalid: %s must contain 1-%d items", field, maxFileBatchPaths)
	}
	out := make([]string, 0, len(raw))
	for i, p := range raw {
		v, err := absPath(fmt.Sprintf("%s[%d]", field, i), p, true)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// batchConflictArg mirrors the agent's parseConflict values. An empty value
// omits the field so the agent applies its default (error).
func batchConflictArg(raw string) (string, error) {
	c := strings.ToLower(strings.TrimSpace(raw))
	switch c {
	case "", "error", "skip", "overwrite", "rename":
		return c, nil
	default:
		return "", fmt.Errorf("args_invalid: conflict must be error, skip, overwrite or rename")
	}
}

func (r *Runner) filesDeleteBatchTool() tool.Tool {
	return tool.Tool{
		Name: "files.delete.batch", Title: "批量删除到回收站", Risk: tool.RiskWrite,
		PathParams: []string{"paths"},
		Desc: "把一个批次里的文件或目录移入面板回收站（POST /v1/files/delete）。" +
			"这是可恢复删除，不传 permanent；保留期内可用 files.trash.list 查看、files.trash.restore 恢复。",
		Schema: json.RawMessage(`{"type":"object","required":["paths"],"properties":{
			"paths":{"type":"array","minItems":1,"maxItems":500,"items":{"type":"string"},"description":"要删除到回收站的绝对路径"}}}`),
		Call: r.run("files", "files.delete.batch", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a fileDeleteBatchArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			paths, err := batchPathsArg("paths", a.Paths)
			if err != nil {
				return nil, err
			}
			out, err := r.call(ctx, http.MethodPost, "/v1/files/delete",
				map[string]any{"paths": paths}, approval("files.delete.batch", "write"), timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) filesDeletePermanentTool() tool.Tool {
	return tool.Tool{
		Name: "files.delete.permanent", Title: "永久删除文件", Risk: tool.RiskDestructive,
		PathParams: []string{"paths"},
		Desc: "永久删除一个批次里的文件或目录（POST /v1/files/delete，permanent:true），不可恢复。" +
			"必须显式传 confirm:\"DELETE\"；只需确认一次，逐项结果在 items 中返回。",
		Schema: json.RawMessage(`{"type":"object","required":["paths","confirm"],"properties":{
			"paths":{"type":"array","minItems":1,"maxItems":500,"items":{"type":"string"},"description":"要永久删除的绝对路径"},
			"confirm":{"type":"string","enum":["DELETE"],"description":"必须为字面量 DELETE"}}}`),
		Call: r.run("files", "files.delete.permanent", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a fileDeletePermanentArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			paths, err := batchPathsArg("paths", a.Paths)
			if err != nil {
				return nil, err
			}
			if a.Confirm != "DELETE" {
				return nil, fmt.Errorf("args_invalid: confirm must be DELETE")
			}
			body := map[string]any{"paths": paths, "permanent": true, "confirm": "DELETE"}
			out, err := r.call(ctx, http.MethodPost, "/v1/files/delete", body,
				approval("files.delete.batch", "write"), timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}
