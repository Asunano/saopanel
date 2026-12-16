package exec

// File management tools beyond read/write: rename, move, copy, delete (to the
// panel trash), list the trash and restore an entry. Every path argument is
// validated as an absolute path here, then held inside $managed by the
// declared PathParams before the call reaches the agent; the agent's policy
// remains the final gate. Files, directories and symlinks are all supported.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"saopanel/pkg/tool"
)

type filePairArgs struct {
	Path string `json:"path"`
	Dest string `json:"dest"`
}

type fileDeleteArgs struct {
	Path string `json:"path"`
}

type fileTrashRestoreArgs struct {
	ID string `json:"id"`
}

// filesRenameTool renames a file or directory in place (the dest carries the
// new complete path, not a directory to move into).
func (r *Runner) filesRenameTool() tool.Tool {
	return tool.Tool{
		Name: "files.rename", Title: "重命名文件或目录", Risk: tool.RiskWrite,
		PathParams: []string{"path", "dest"},
		Desc: "重命名节点上的文件、目录或符号链接（POST /v1/files/rename）。" +
			"dest 是改名后的完整绝对路径（含新名称），必须不存在且不能与 path 相同或在源目录内部；文件和目录都支持。",
		Schema: json.RawMessage(`{"type":"object","required":["path","dest"],"properties":{
			"path":{"type":"string","description":"要重命名的文件、目录或符号链接的完整绝对路径"},
			"dest":{"type":"string","description":"重命名后的完整绝对路径（含新名称），必须不存在，文件和目录都支持"}}}`),
		Call: r.run("files", "files.rename", func(ctx context.Context, raw json.RawMessage) (any, error) {
			return r.runFilePair(ctx, raw, "/v1/files/rename", "files.rename")
		}),
	}
}

// filesMoveTool moves a file or directory to another path on the same node.
func (r *Runner) filesMoveTool() tool.Tool {
	return tool.Tool{
		Name: "files.move", Title: "移动文件或目录", Risk: tool.RiskWrite,
		PathParams: []string{"path", "dest"},
		Desc: "把节点上的文件、目录或符号链接移动到新路径（POST /v1/files/move）。" +
			"dest 是移动后的完整绝对路径（含目标名称，不是已有目录），必须不存在；不能移动到源目录内部；文件和目录都支持。",
		Schema: json.RawMessage(`{"type":"object","required":["path","dest"],"properties":{
			"path":{"type":"string","description":"要移动的文件、目录或符号链接的完整绝对路径"},
			"dest":{"type":"string","description":"移动后的完整绝对路径（含目标名称），必须不存在且不能在源目录内部，文件和目录都支持"}}}`),
		Call: r.run("files", "files.move", func(ctx context.Context, raw json.RawMessage) (any, error) {
			return r.runFilePair(ctx, raw, "/v1/files/move", "files.move")
		}),
	}
}

// filesCopyTool copies one file or an entire directory tree to a new path.
func (r *Runner) filesCopyTool() tool.Tool {
	return tool.Tool{
		Name: "files.copy", Title: "复制文件或目录", Risk: tool.RiskWrite,
		PathParams: []string{"path", "dest"},
		Desc: "复制文件或整个目录树到新的路径（POST /v1/files/copy）。" +
			"dest 是复制后的完整绝对路径，必须不存在且不能在源目录内部；文件、目录和符号链接都支持。",
		Schema: json.RawMessage(`{"type":"object","required":["path","dest"],"properties":{
			"path":{"type":"string","description":"要复制的文件、目录或符号链接的完整绝对路径"},
			"dest":{"type":"string","description":"复制后的完整绝对路径，必须不存在且不能在源目录内部，文件和目录都支持"}}}`),
		Call: r.run("files", "files.copy", func(ctx context.Context, raw json.RawMessage) (any, error) {
			return r.runFilePair(ctx, raw, "/v1/files/copy", "files.copy")
		}),
	}
}

// runFilePair validates the shared {path, dest} pair and posts it to one of
// the rename/move/copy routes.
func (r *Runner) runFilePair(ctx context.Context, raw json.RawMessage,
	route, toolName string) (any, error) {
	var a filePairArgs
	if err := decodeArgs(raw, &a); err != nil {
		return nil, argsErr(err)
	}
	src, err := absPath("path", a.Path, true)
	if err != nil {
		return nil, err
	}
	dst, err := absPath("dest", a.Dest, true)
	if err != nil {
		return nil, err
	}
	if filepath.Clean(src) == filepath.Clean(dst) {
		return nil, fmt.Errorf("args_invalid: dest 不能与 path 相同")
	}
	out, err := r.call(ctx, http.MethodPost, route,
		map[string]string{"path": src, "dest": dst},
		approval(toolName, "write"), timeMinute)
	if err != nil {
		return nil, err
	}
	return dataObject(out), nil
}

// filesDeleteTool moves a path into the panel trash; it is not a permanent
// unlink. The agent requires confirm to equal the base name.
func (r *Runner) filesDeleteTool() tool.Tool {
	return tool.Tool{
		Name: "files.delete", Title: "删除到回收站", Risk: tool.RiskWrite,
		PathParams: []string{"path"},
		Desc: "删除文件或目录（含符号链接）——移入面板回收站，不是立即永久删除（DELETE /v1/files）。" +
			"保留期内可用 files.trash.list 查看、files.trash.restore 恢复到原路径；返回 trash_id/expires_at。" +
			"如需永久删除，请由用户在文件页操作。",
		Schema: json.RawMessage(`{"type":"object","required":["path"],"properties":{
			"path":{"type":"string","description":"要删除的文件、目录或符号链接的完整绝对路径"}}}`),
		Call: r.run("files", "files.delete", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a fileDeleteArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			p, err := absPath("path", a.Path, true)
			if err != nil {
				return nil, err
			}
			q := "path=" + url.QueryEscape(p) + "&confirm=" + url.QueryEscape(filepath.Base(p))
			out, err := r.call(ctx, http.MethodDelete, "/v1/files?"+q, nil,
				approval("files.delete", "write"), timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

// filesTrashListTool lists the panel trash (a read, no approval).
func (r *Runner) filesTrashListTool() tool.Tool {
	return tool.Tool{
		Name: "files.trash.list", Title: "查看回收站", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "列出节点面板回收站的条目（GET /v1/files/trash）：trash_id、原路径、删除/过期时间与大小。恢复前先查看。",
		Schema: json.RawMessage(`{"type":"object","properties":{}}`),
		Call: r.run("files", "files.trash.list", func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := decodeArgs(raw, &struct{}{}); err != nil {
				return nil, argsErr(err)
			}
			out, err := r.call(ctx, http.MethodGet, "/v1/files/trash", nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

// filesTrashRestoreTool restores one trashed path to its original location.
func (r *Runner) filesTrashRestoreTool() tool.Tool {
	return tool.Tool{
		Name: "files.trash.restore", Title: "从回收站恢复", Risk: tool.RiskWrite,
		Desc: "把回收站条目恢复到原路径（POST /v1/files/trash/restore）；原路径已存在会返回 dest_exists。",
		Schema: json.RawMessage(`{"type":"object","required":["id"],"properties":{
			"id":{"type":"string","description":"回收站条目的 trash_id（先用 files.trash.list 查看）"}}}`),
		Call: r.run("files", "files.trash.restore", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a fileTrashRestoreArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			id := strings.TrimSpace(a.ID)
			if id == "" {
				return nil, fmt.Errorf("args_invalid: id 不能为空")
			}
			if len(id) > 128 || strings.ContainsAny(id, "/\\?#% \t\x00") {
				return nil, fmt.Errorf("args_invalid: id 含非法字符")
			}
			out, err := r.call(ctx, http.MethodPost, "/v1/files/trash/restore",
				map[string]string{"id": id}, approval("files.trash.restore", "write"), timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}
