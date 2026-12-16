package exec

// File skills: read a file the assistant needs (an attachment, a config), write
// text files, create directories, copy an uploaded attachment into a site root,
// extract an archive and pack one. They use the agent's existing file routes.
// Declared path arguments are additionally held inside $managed by invoke/loop,
// and the agent's policy remains the final gate.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"saopanel/internal/ai/agentlink"
	"saopanel/pkg/tool"
)

type fileReadArgs struct {
	Path string `json:"path"`
}

type fileListArgs struct {
	Path   string `json:"path"`
	Limit  int    `json:"limit,omitempty"`
	Offset int    `json:"offset,omitempty"`
}

type fileUploadArgs struct {
	SourcePath string `json:"source_path"`
	TargetPath string `json:"target_path"`
	Conflict   string `json:"conflict,omitempty"`
}

type fileExtractArgs struct {
	Path string `json:"path"`
	Dest string `json:"dest"`
}

type fileArchiveArgs struct {
	Paths  []string `json:"paths"`
	Dest   string   `json:"dest"`
	Format string   `json:"format,omitempty"`
}

const maxFileWriteContent = 256 << 10

type fileWriteArgs struct {
	Path      string  `json:"path"`
	Content   *string `json:"content"`
	Overwrite bool    `json:"overwrite,omitempty"`
}

type fileMkdirArgs struct {
	Path string `json:"path"`
}

func (r *Runner) fileTools() []tool.Tool {
	return []tool.Tool{r.filesReadTool(), r.filesListTool(), r.filesWriteTool(),
		r.filesMkdirTool(), r.filesUploadTool(), r.filesExtractTool(), r.filesArchiveTool(),
		r.filesRenameTool(), r.filesMoveTool(), r.filesCopyTool(),
		r.filesDeleteTool(), r.filesTrashListTool(), r.filesTrashRestoreTool(),
		r.filesSearchTool(), r.filesStatTool(), r.filesPropertiesTool(),
		r.filesTouchTool(), r.filesChmodTool(), r.filesChownTool(),
		r.filesRenameBatchTool(), r.filesCopyBatchTool(), r.filesMoveBatchTool(),
		r.filesDeleteBatchTool(), r.filesDeletePermanentTool(), r.filesTrashPurgeTool()}
}

func (r *Runner) filesListTool() tool.Tool {
	return tool.Tool{
		Name: "files.list", Title: "列目录", Risk: tool.RiskRead, Idempotent: true,
		PathParams: []string{"path"},
		Desc:       "列出节点上一个目录的条目（GET /v1/files?path=）。解压/建站前确认目标位置用。",
		Schema: json.RawMessage(`{"type":"object","required":["path"],"properties":{
			"path":{"type":"string"},"limit":{"type":"integer"},"offset":{"type":"integer"}}}`),
		Call: r.run("files", "files.list", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a fileListArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			p, err := absPath("path", a.Path, true)
			if err != nil {
				return nil, err
			}
			q := "path=" + url.QueryEscape(p)
			if a.Limit > 0 {
				q += fmt.Sprintf("&limit=%d", a.Limit)
			}
			if a.Offset > 0 {
				q += fmt.Sprintf("&offset=%d", a.Offset)
			}
			out, err := r.call(ctx, "GET", "/v1/files?"+q, nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) filesExtractTool() tool.Tool {
	return tool.Tool{
		Name: "files.extract", Title: "解压归档", Risk: tool.RiskWrite,
		PathParams: []string{"path", "dest"},
		Desc:       "把节点上的压缩包解压到目标目录（POST /v1/files/extract）。附件里的站点代码/安装包由此落地。",
		Schema: json.RawMessage(`{"type":"object","required":["path","dest"],"properties":{
			"path":{"type":"string","description":"压缩包绝对路径"},
			"dest":{"type":"string","description":"目标目录绝对路径"}}}`),
		Call: r.run("files", "files.extract", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a fileExtractArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			p, err := absPath("path", a.Path, true)
			if err != nil {
				return nil, err
			}
			dest, err := absPath("dest", a.Dest, true)
			if err != nil {
				return nil, err
			}
			out, err := r.call(ctx, "POST", "/v1/files/extract",
				map[string]string{"path": p, "dest": dest},
				approval("files.extract", "write"), 10*time.Minute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) filesReadTool() tool.Tool {
	return tool.Tool{
		Name: "files.read", Title: "读取文件", Risk: tool.RiskRead, Idempotent: true,
		PathParams: []string{"path"},
		Desc:       "按绝对路径读取节点上的文本文件（GET /v1/files/content，节点限制单次读取大小）。附件路径由对话给出。",
		Schema: json.RawMessage(`{"type":"object","required":["path"],"properties":{
				"path":{"type":"string","description":"节点上的绝对路径"}}}`),
		Call: r.run("files", "files.read", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a fileReadArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			p, err := absPath("path", a.Path, true)
			if err != nil {
				return nil, err
			}
			body, err := r.callRaw(ctx, "/v1/files/content?path="+url.QueryEscape(p), timeMinute)
			if err != nil {
				return nil, err
			}
			return map[string]any{"path": p, "content": body, "bytes": len(body)}, nil
		}),
	}
}

func (r *Runner) filesWriteTool() tool.Tool {
	return tool.Tool{
		Name: "files.write", Title: "写入文本文件", Risk: tool.RiskWrite,
		PathParams: []string{"path"},
		Desc: "把文本内容写入节点上的绝对路径（PUT /v1/files/content，单次最大 256 KiB）。" +
			"默认只创建新文件，已存在会返回 already_exists；覆盖已有文件必须传 overwrite:true（先取 etag 再带 If-Match 写入）。",
		Schema: json.RawMessage(`{"type":"object","required":["path","content"],"properties":{
				"path":{"type":"string","description":"目标文件绝对路径"},
				"content":{"type":"string","description":"文件文本内容，最大 256 KiB"},
				"overwrite":{"type":"boolean","description":"覆盖已有文件，默认 false"}}}`),
		Call: r.run("files", "files.write", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a fileWriteArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			p, err := absPath("path", a.Path, true)
			if err != nil {
				return nil, err
			}
			if a.Content == nil {
				return nil, fmt.Errorf("args_invalid: content is required")
			}
			if len(*a.Content) > maxFileWriteContent {
				return nil, fmt.Errorf("args_invalid: content exceeds %d bytes", maxFileWriteContent)
			}
			out, err := r.writeFile(ctx, p, []byte(*a.Content), a.Overwrite)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) writeFile(ctx context.Context, path string, content []byte,
	overwrite bool) (json.RawMessage, error) {
	hdr := http.Header{"Content-Type": {"text/plain; charset=utf-8"}}
	ap := approval("files.write", "write")
	if !overwrite {
		hdr.Set("If-None-Match", "*")
	} else {
		etag, exists, err := r.fileStatETag(ctx, path)
		if err != nil {
			return nil, err
		}
		if exists && etag != "" {
			hdr.Set("If-Match", etag)
		} else if !exists {
			hdr.Set("If-None-Match", "*")
		}
	}
	return r.callBytesWithHeader(ctx, "PUT", "/v1/files/content?path="+url.QueryEscape(path),
		content, ap, timeMinute, hdr)
}

// fileStatETag reads the content etag an overwrite write must echo in If-Match.
// A missing path (404/path_not_found) is not an error: the caller creates it.
func (r *Runner) fileStatETag(ctx context.Context, path string) (string, bool, error) {
	out, err := r.call(ctx, http.MethodGet, "/v1/files/stat?path="+url.QueryEscape(path),
		nil, nil, timeMinute)
	if err != nil {
		var failure *agentlink.Failure
		if errors.As(err, &failure) && (failure.Status == http.StatusNotFound ||
			failure.Code == "path_not_found" || failure.Code == "not_found") {
			return "", false, nil
		}
		return "", false, err
	}
	var stat struct {
		ETag string `json:"etag"`
	}
	if err := json.Unmarshal(out, &stat); err != nil {
		return "", false, fmt.Errorf("agent_bad_response: 无法解析文件状态：%v", err)
	}
	return stat.ETag, true, nil
}

func (r *Runner) filesMkdirTool() tool.Tool {
	return tool.Tool{
		Name: "files.mkdir", Title: "创建目录", Risk: tool.RiskWrite,
		PathParams: []string{"path"},
		Desc:       "在节点上创建一个目录（POST /v1/files/directories）；目录已存在返回 path_exists。",
		Schema: json.RawMessage(`{"type":"object","required":["path"],"properties":{
				"path":{"type":"string","description":"要创建的目录绝对路径"}}}`),
		Call: r.run("files", "files.mkdir", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a fileMkdirArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			p, err := absPath("path", a.Path, true)
			if err != nil {
				return nil, err
			}
			out, err := r.call(ctx, "POST", "/v1/files/directories",
				map[string]string{"path": p}, approval("files.mkdir", "write"), timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) filesUploadTool() tool.Tool {
	return tool.Tool{
		Name: "files.upload", Title: "上传附件到目标路径", Risk: tool.RiskWrite,
		PathParams: []string{"source_path", "target_path"},
		Desc: "把对话附件（或节点上已有文件）复制到目标路径（POST /v1/files/copy）。" +
			"浏览器上传由附件通道完成，这里只做节点内的落地。",
		Schema: json.RawMessage(`{"type":"object","required":["source_path","target_path"],"properties":{
				"source_path":{"type":"string","description":"附件 original.bin 的绝对路径"},
				"target_path":{"type":"string","description":"目标绝对路径（含文件名或目录）"},
				"conflict":{"type":"string","enum":["skip","overwrite","rename"],"description":"目标已存在时的策略"}}}`),
		Call: r.run("files", "files.upload", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a fileUploadArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			src, err := absPath("source_path", a.SourcePath, true)
			if err != nil {
				return nil, err
			}
			dst, err := absPath("target_path", a.TargetPath, true)
			if err != nil {
				return nil, err
			}
			body := map[string]string{"path": src, "dest": dst}
			if c := strings.TrimSpace(a.Conflict); c != "" {
				body["conflict"] = c
			}
			out, err := r.call(ctx, "POST", "/v1/files/copy", body,
				approval("files.copy", "write"), 5*time.Minute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) filesArchiveTool() tool.Tool {
	return tool.Tool{
		Name: "files.archive", Title: "打包归档", Risk: tool.RiskWrite,
		PathParams: []string{"paths", "dest"},
		Desc:       "把若干路径打包成一个归档（POST /v1/files/compress）。用于备份站点文件后下载。",
		Schema: json.RawMessage(`{"type":"object","required":["paths","dest"],"properties":{
				"paths":{"type":"array","items":{"type":"string"},"description":"要打包的绝对路径"},
				"dest":{"type":"string","description":"归档文件绝对路径"},
				"format":{"type":"string","enum":["tar.gz","tar","zip"]}}}`),
		Call: r.run("files", "files.archive", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a fileArchiveArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			if len(a.Paths) == 0 {
				return nil, fmt.Errorf("args_invalid: paths is required")
			}
			paths := make([]string, 0, len(a.Paths))
			for i, p := range a.Paths {
				v, err := absPath(fmt.Sprintf("paths[%d]", i), p, true)
				if err != nil {
					return nil, err
				}
				paths = append(paths, v)
			}
			dest, err := absPath("dest", a.Dest, true)
			if err != nil {
				return nil, err
			}
			body := map[string]any{"paths": paths, "dest": dest}
			if f := strings.TrimSpace(a.Format); f != "" {
				body["format"] = f
			}
			out, err := r.call(ctx, "POST", "/v1/files/compress", body,
				approval("files.compress", "write"), 10*time.Minute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}
