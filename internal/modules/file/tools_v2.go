package file

// v2 capability surface: permission edits, archive round-trips and the trash
// lifecycle. Risk classes match the pipeline: every mutation needs approval;
// permanent purge is destructive.

import (
	"context"
	"encoding/json"
	"fmt"

	"saopanel/pkg/tool"
)

func requiredPath(raw json.RawMessage) (pathArgs, error) {
	var a pathArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return a, err
	}
	if a.Path == "" {
		return a, fmt.Errorf("path is required")
	}
	return a, nil
}

func (m *Module) chmodTool() tool.Tool {
	return tool.Tool{
		Name: "file.chmod", Title: "修改权限", Risk: tool.RiskWrite,
		Desc: "修改文件或目录的权限位（八进制 0-7777）", PathParams: []string{"path"},
		Schema: mustJSON(`{"type":"object","required":["path","mode"],"properties":{"path":{"type":"string"},"mode":{"type":"string","pattern":"^0?[0-7]{1,4}$"}}}`),
		Validate: func(raw json.RawMessage) error {
			var a chmodArgs
			if err := json.Unmarshal(raw, &a); err != nil {
				return err
			}
			if a.Path == "" {
				return fmt.Errorf("path is required")
			}
			_, _, err := parseMode(a.Mode)
			return err
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a chmodArgs
			_ = json.Unmarshal(raw, &a)
			return m.chmod(ctx, a)
		},
	}
}

func (m *Module) chownTool() tool.Tool {
	return tool.Tool{
		Name: "file.chown", Title: "修改属主", Risk: tool.RiskWrite,
		Desc: "修改文件或目录的属主/属组（名称，不允许 shell 字符）", PathParams: []string{"path"},
		Schema: mustJSON(`{"type":"object","required":["path"],"properties":{"path":{"type":"string"},"user":{"type":"string"},"group":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error {
			var a chownArgs
			if err := json.Unmarshal(raw, &a); err != nil {
				return err
			}
			if a.Path == "" {
				return fmt.Errorf("path is required")
			}
			if a.User == "" && a.Group == "" {
				return fmt.Errorf("user or group is required")
			}
			if err := validateOwnerName("user", a.User); err != nil {
				return err
			}
			return validateOwnerName("group", a.Group)
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a chownArgs
			_ = json.Unmarshal(raw, &a)
			return m.chown(ctx, a)
		},
	}
}

func (m *Module) compressTool() tool.Tool {
	return tool.Tool{
		Name: "file.compress", Title: "压缩", Risk: tool.RiskWrite,
		Desc: "把一个或多个路径压缩为 tar.gz 或 zip", PathParams: []string{"dest"},
		Schema: mustJSON(`{"type":"object","required":["paths","dest"],"properties":{"paths":{"type":"array","minItems":1,"items":{"type":"string"}},"dest":{"type":"string"},"format":{"type":"string","enum":["tar.gz","zip"]}}}`),
		Validate: func(raw json.RawMessage) error {
			var a compressArgs
			if err := json.Unmarshal(raw, &a); err != nil {
				return err
			}
			if len(a.Paths) == 0 || a.Dest == "" {
				return fmt.Errorf("paths and dest are required")
			}
			return nil
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a compressArgs
			_ = json.Unmarshal(raw, &a)
			return m.compress(ctx, a)
		},
	}
}

func (m *Module) extractTool() tool.Tool {
	return tool.Tool{
		Name: "file.extract", Title: "解压", Risk: tool.RiskWrite,
		Desc: "把 tar.gz 或 zip 解压到目标目录；拒绝越界、符号链接与超大条目", PathParams: []string{"path", "dest"},
		Schema: mustJSON(`{"type":"object","required":["path","dest"],"properties":{"path":{"type":"string"},"dest":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error {
			var a extractArgs
			if err := json.Unmarshal(raw, &a); err != nil {
				return err
			}
			if a.Path == "" || a.Dest == "" {
				return fmt.Errorf("path and dest are required")
			}
			return nil
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a extractArgs
			_ = json.Unmarshal(raw, &a)
			return m.extract(ctx, a)
		},
	}
}

func (m *Module) trashListTool() tool.Tool {
	return tool.Tool{
		Name: "file.trash_list", Title: "回收站列表", Risk: tool.RiskRead,
		Desc:     "列出回收站条目、原路径、删除时间、大小与 sha256",
		Schema:   mustJSON(`{"type":"object","properties":{}}`),
		Validate: func(json.RawMessage) error { return nil },
		Call: func(ctx context.Context, _ json.RawMessage) (any, error) {
			return m.trashList(ctx)
		},
	}
}

func (m *Module) trashRestoreTool() tool.Tool {
	return tool.Tool{
		Name: "file.trash_restore", Title: "从回收站恢复", Risk: tool.RiskWrite,
		Desc:   "把回收站条目恢复到原路径；目标已存在时明确报错",
		Schema: mustJSON(`{"type":"object","required":["id"],"properties":{"id":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error {
			var a trashIDArgs
			if err := json.Unmarshal(raw, &a); err != nil {
				return err
			}
			if a.ID == "" {
				return fmt.Errorf("id is required")
			}
			return nil
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a trashIDArgs
			_ = json.Unmarshal(raw, &a)
			return m.restoreFromTrash(ctx, a.ID)
		},
	}
}

func (m *Module) trashPurgeTool() tool.Tool {
	return tool.Tool{
		Name: "file.trash_purge", Title: "彻底删除", Risk: tool.RiskDestructive,
		Desc:   "永久删除一个回收站条目，或 all=true 清空回收站",
		Schema: mustJSON(`{"type":"object","properties":{"id":{"type":"string"},"all":{"type":"boolean"}}}`),
		Validate: func(raw json.RawMessage) error {
			var a trashPurgeArgs
			if err := json.Unmarshal(raw, &a); err != nil {
				return err
			}
			if !a.All && a.ID == "" {
				return fmt.Errorf("id is required unless all is true")
			}
			return nil
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a trashPurgeArgs
			_ = json.Unmarshal(raw, &a)
			return m.purgeTrash(ctx, a.ID, a.All)
		},
	}
}
