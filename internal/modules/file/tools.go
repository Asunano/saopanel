package file

// Tool implementations. Everything that writes goes through m.apply, which is
// the pipeline call; nothing here opens a file for writing.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/safety/pipeline"
	"saopanel/pkg/tool"
)

const (
	maxReadBytes  = 1 << 20 // invoke bodies stay small; big files use download
	maxSearchHits = 200
	maxWalk       = 50000
)

func (m *Module) listTool() tool.Tool {
	return tool.Tool{
		Name: "file.list", Title: "列目录", Risk: tool.RiskRead,
		Desc: "列出目录下的文件与子目录，含隐藏项", PathParams: []string{"path"},
		Schema: mustJSON(`{"type":"object","required":["path"],"properties":{"path":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error {
			var a pathArgs
			if err := json.Unmarshal(raw, &a); err != nil {
				return err
			}
			if a.Path == "" {
				return fmt.Errorf("path is required")
			}
			return nil
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a pathArgs
			_ = json.Unmarshal(raw, &a)
			real, err := m.resolve(a.Path, policy.ModeRead)
			if err != nil {
				return nil, err
			}
			des, err := os.ReadDir(real)
			if errors.Is(err, fs.ErrNotExist) {
				// A policy root may not have been created yet (a new workspace
				// slot). An empty listing is the honest answer; ENOENT here was
				// surfacing as an internal 500 on the file page.
				return map[string]any{"path": real, "entries": []entry{}}, nil
			}
			if err != nil {
				return nil, err
			}
			out := make([]entry, 0, len(des))
			for _, de := range des {
				info, err := de.Info()
				if err != nil {
					continue
				}
				out = append(out, entry{
					Name: de.Name(), Path: filepath.Join(real, de.Name()), Dir: de.IsDir(),
					Size: info.Size(), Mode: info.Mode().String(),
					Perm: fmt.Sprintf("%04o", info.Mode().Perm()), ModTime: info.ModTime(),
				})
			}
			return map[string]any{"path": real, "entries": out}, nil
		},
	}
}

func (m *Module) statTool() tool.Tool {
	return tool.Tool{
		Name: "file.stat", Title: "文件属性", Risk: tool.RiskRead,
		Desc: "查看路径的类型、大小、权限与修改时间", PathParams: []string{"path"},
		Schema: mustJSON(`{"type":"object","required":["path"],"properties":{"path":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error {
			var a pathArgs
			if err := json.Unmarshal(raw, &a); err != nil {
				return err
			}
			if a.Path == "" {
				return fmt.Errorf("path is required")
			}
			return nil
		},
		Call: func(_ context.Context, raw json.RawMessage) (any, error) {
			var a pathArgs
			_ = json.Unmarshal(raw, &a)
			real, err := m.resolve(a.Path, policy.ModeRead)
			if err != nil {
				return nil, err
			}
			info, err := os.Lstat(real)
			if err != nil {
				return nil, err
			}
			return entry{Name: info.Name(), Path: real, Dir: info.IsDir(), Size: info.Size(),
				Mode: info.Mode().String(), Perm: fmt.Sprintf("%04o", info.Mode().Perm()),
				ModTime: info.ModTime()}, nil
		},
	}
}

func (m *Module) readTool() tool.Tool {
	return tool.Tool{
		Name: "file.read", Title: "读文件", Risk: tool.RiskRead,
		Desc: "读取文本内容，可用 max_bytes 限制长度", PathParams: []string{"path"},
		Schema: mustJSON(`{"type":"object","required":["path"],"properties":{"path":{"type":"string"},"max_bytes":{"type":"integer"}}}`),
		Validate: func(raw json.RawMessage) error {
			var a readArgs
			if err := json.Unmarshal(raw, &a); err != nil {
				return err
			}
			if a.Path == "" {
				return fmt.Errorf("path is required")
			}
			if a.MaxBytes < 0 || a.MaxBytes > maxReadBytes {
				return fmt.Errorf("max_bytes must be between 0 and %d", maxReadBytes)
			}
			return nil
		},
		Call: func(_ context.Context, raw json.RawMessage) (any, error) {
			var a readArgs
			_ = json.Unmarshal(raw, &a)
			limit := a.MaxBytes
			if limit <= 0 {
				limit = maxReadBytes
			}
			f, err := m.deps.Policy.Open(a.Path, policy.ModeRead)
			if err != nil {
				return nil, err
			}
			defer f.Close()
			buf, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
			if err != nil {
				return nil, err
			}
			if len(buf) > 0 && strings.ContainsRune(string(buf[:min(512, len(buf))]), 0) {
				return nil, &toolError{code: "args_invalid", msg: "file looks binary; use the download endpoint"}
			}
			truncated := len(buf) > limit
			if truncated {
				buf = buf[:limit]
			}
			return map[string]any{"path": a.Path, "content": string(buf), "truncated": truncated}, nil
		},
	}
}

func (m *Module) searchTool() tool.Tool {
	return tool.Tool{
		Name: "file.search", Title: "搜索文件名", Risk: tool.RiskRead,
		Desc: "在 root 下按文件名子串搜索，返回命中路径", PathParams: []string{"root"},
		Schema: mustJSON(`{"type":"object","required":["root","query"],"properties":{"root":{"type":"string"},"query":{"type":"string"},"limit":{"type":"integer"}}}`),
		Validate: func(raw json.RawMessage) error {
			var a searchArgs
			if err := json.Unmarshal(raw, &a); err != nil {
				return err
			}
			if a.Root == "" || a.Query == "" {
				return fmt.Errorf("root and query are required")
			}
			return nil
		},
		Call: func(_ context.Context, raw json.RawMessage) (any, error) {
			var a searchArgs
			_ = json.Unmarshal(raw, &a)
			real, err := m.resolve(a.Root, policy.ModeRead)
			if err != nil {
				return nil, err
			}
			limit := a.Limit
			if limit <= 0 || limit > maxSearchHits {
				limit = maxSearchHits
			}
			needle := strings.ToLower(a.Query)
			var hits []entry
			visited := 0
			err = filepath.WalkDir(real, func(p string, d os.DirEntry, err error) error {
				if err != nil {
					return nil // unreadable subtree: skip, do not fail the search
				}
				visited++
				if visited > maxWalk || len(hits) >= limit {
					return filepath.SkipAll
				}
				if p != real && strings.HasPrefix(d.Name(), ".") {
					if d.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if strings.Contains(strings.ToLower(d.Name()), needle) {
					hits = append(hits, searchHit(p, d))
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
			return map[string]any{"root": real, "hits": hits, "truncated": len(hits) >= limit}, nil
		},
	}
}

// searchHit builds one result. The entry can disappear between WalkDir and
// Info; returning the hit without stat data is better than panicking on a nil
// FileInfo (and better than hiding a name the user can still see).
func searchHit(path string, d os.DirEntry) entry {
	info, err := d.Info()
	if err != nil {
		return entry{Name: d.Name(), Path: path, Dir: d.IsDir()}
	}
	return entry{Name: d.Name(), Path: path, Dir: d.IsDir(),
		Size: info.Size(), Mode: info.Mode().String(),
		Perm: fmt.Sprintf("%04o", info.Mode().Perm())}
}

// ---- writes ----

func (m *Module) writeTool() tool.Tool {
	return tool.Tool{
		Name: "file.write", Title: "写文件", Risk: tool.RiskWrite, Idempotent: false,
		Desc: "写入或覆盖文件内容，走快照与审批", PathParams: []string{"path"},
		Schema: mustJSON(`{"type":"object","required":["path","content"],"properties":{"path":{"type":"string"},"content":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error {
			var a struct {
				Path    string `json:"path"`
				Content string `json:"content"`
			}
			if err := json.Unmarshal(raw, &a); err != nil {
				return err
			}
			if a.Path == "" {
				return fmt.Errorf("path is required")
			}
			return nil
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				Path    string `json:"path"`
				Content string `json:"content"`
			}
			_ = json.Unmarshal(raw, &a)
			return m.apply(ctx, "file.write", pipeline.Op{Kind: pipeline.OpWrite, Path: a.Path, Data: []byte(a.Content)})
		},
	}
}

func (m *Module) mkdirTool() tool.Tool {
	return tool.Tool{
		Name: "file.mkdir", Title: "建目录", Risk: tool.RiskWrite,
		Desc: "创建目录，父级不存在时一并创建", PathParams: []string{"path"},
		Schema: mustJSON(`{"type":"object","required":["path"],"properties":{"path":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error {
			var a pathArgs
			if err := json.Unmarshal(raw, &a); err != nil {
				return err
			}
			if a.Path == "" {
				return fmt.Errorf("path is required")
			}
			return nil
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a pathArgs
			_ = json.Unmarshal(raw, &a)
			return m.apply(ctx, "file.mkdir", pipeline.Op{Kind: pipeline.OpMkdir, Path: a.Path, Mode: 0o755})
		},
	}
}

func (m *Module) renameTool() tool.Tool {
	return tool.Tool{
		Name: "file.rename", Title: "重命名", Risk: tool.RiskWrite,
		Desc: "在同一目录内改名为 dest", PathParams: []string{"path", "dest"},
		Schema:   mustJSON(`{"type":"object","required":["path","dest"],"properties":{"path":{"type":"string"},"dest":{"type":"string"}}}`),
		Validate: twoPaths, Call: m.renameCall("file.rename"),
	}
}

func (m *Module) moveTool() tool.Tool {
	return tool.Tool{
		Name: "file.move", Title: "移动", Risk: tool.RiskWrite,
		Desc: "把 path 移动为 dest（可跨目录）", PathParams: []string{"path", "dest"},
		Schema:   mustJSON(`{"type":"object","required":["path","dest"],"properties":{"path":{"type":"string"},"dest":{"type":"string"}}}`),
		Validate: twoPaths, Call: m.renameCall("file.move"),
	}
}

func twoPaths(raw json.RawMessage) error {
	var a moveArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return err
	}
	if a.Path == "" || a.Dest == "" {
		return fmt.Errorf("path and dest are required")
	}
	return nil
}

func (m *Module) renameCall(name string) func(context.Context, json.RawMessage) (any, error) {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var a moveArgs
		_ = json.Unmarshal(raw, &a)
		return m.apply(ctx, name, pipeline.Op{Kind: pipeline.OpRename, Path: a.Path, Dest: a.Dest})
	}
}

func (m *Module) copyTool() tool.Tool {
	return tool.Tool{
		Name: "file.copy", Title: "复制", Risk: tool.RiskWrite,
		Desc: "把 path 复制到 dest", PathParams: []string{"path", "dest"},
		Schema:   mustJSON(`{"type":"object","required":["path","dest"],"properties":{"path":{"type":"string"},"dest":{"type":"string"}}}`),
		Validate: twoPaths,
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a moveArgs
			_ = json.Unmarshal(raw, &a)
			return m.apply(ctx, "file.copy", pipeline.Op{Kind: pipeline.OpCopy, Path: a.Path, Dest: a.Dest})
		},
	}
}

func (m *Module) deleteTool() tool.Tool {
	return tool.Tool{
		Name: "file.delete", Title: "删除", Risk: tool.RiskWrite,
		Desc: "把文件或目录移入回收站（默认保留 7 天），走快照、审批与审计", PathParams: []string{"path"},
		Schema: mustJSON(`{"type":"object","required":["path"],"properties":{"path":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error {
			var a pathArgs
			if err := json.Unmarshal(raw, &a); err != nil {
				return err
			}
			if a.Path == "" {
				return fmt.Errorf("path is required")
			}
			return nil
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a pathArgs
			_ = json.Unmarshal(raw, &a)
			return m.deleteToTrash(ctx, a.Path)
		},
	}
}

// apply is the single write door: every mutation tool funnels through it.
func (m *Module) apply(ctx context.Context, name string, ops ...pipeline.Op) (any, error) {
	if err := m.ready(); err != nil {
		return nil, err
	}
	res, err := m.deps.Pipeline.Run(ctx, pipeline.Request{
		Tool: name, Actor: actorFrom(ctx), ApprovalID: approval.IDFrom(ctx), Ops: ops,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"snapshot_id": res.SnapshotID, "sha256": res.SHA256, "bytes": res.Bytes}, nil
}

// resolve turns a user path into the canonical one policy approved.
func (m *Module) resolve(path string, mode policy.Mode) (string, error) {
	d := m.deps.Policy.Decide(path, mode)
	if !d.Allowed {
		return "", &policy.DeniedError{Path: d.Path, Reason: d.Reason, Zone: d.Zone}
	}
	return d.Path, nil
}

// actorFrom is the audit actor. Until sessions carry a user into tools it is
// the panel itself; the field is already in the audit row so nothing changes
// when it becomes the logged-in name.
func actorFrom(ctx context.Context) string {
	if a := approval.ActorFrom(ctx); a != "" {
		return a
	}
	return "panel"
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
