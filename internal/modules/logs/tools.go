package logs

// Read-only tools: list sources, query a bounded window, aggregate errors.

import (
	"context"
	"encoding/json"
	"fmt"

	"saopanel/pkg/tool"
)

func (m *Module) sourcesTool() tool.Tool {
	return tool.Tool{
		Name: "logs.sources", Title: "日志源", Risk: tool.RiskRead,
		Desc:   "列出可查询的日志源（面板、节点、站点）",
		Schema: mustJSON(`{"type":"object","properties":{}}`),
		Call: func(context.Context, json.RawMessage) (any, error) {
			return map[string]any{"sources": m.Sources()}, nil
		},
	}
}

func (m *Module) queryTool() tool.Tool {
	return tool.Tool{
		Name: "logs.query", Title: "查日志", Risk: tool.RiskRead,
		Desc:   "查询日志源最近 N 行，可用 since 限定时间",
		Schema: mustJSON(`{"type":"object","required":["source"],"properties":{"source":{"type":"string"},"since":{"type":"string"},"lines":{"type":"integer"}}}`),
		Validate: func(raw json.RawMessage) error {
			var a struct {
				Source string `json:"source"`
				Lines  int    `json:"lines"`
			}
			if err := json.Unmarshal(raw, &a); err != nil {
				return err
			}
			if a.Source == "" {
				return fmt.Errorf("source is required")
			}
			if a.Lines < 0 || a.Lines > maxLines {
				return fmt.Errorf("lines must be between 0 and %d", maxLines)
			}
			return nil
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				Source string `json:"source"`
				Since  string `json:"since"`
				Lines  int    `json:"lines"`
			}
			_ = json.Unmarshal(raw, &a)
			src, ok := m.source(a.Source)
			if !ok {
				return nil, fmt.Errorf("unknown source %q", a.Source)
			}
			lines, err := m.querySource(ctx, src, a.Since, a.Lines)
			if err != nil {
				return nil, err
			}
			return map[string]any{"source": src.ID, "lines": lines, "count": len(lines)}, nil
		},
	}
}

func (m *Module) errorsTool() tool.Tool {
	return tool.Tool{
		Name: "logs.errors", Title: "错误聚合", Risk: tool.RiskRead,
		Desc:   "把错误行按指纹分组并统计次数",
		Schema: mustJSON(`{"type":"object","required":["source"],"properties":{"source":{"type":"string"},"since":{"type":"string"},"lines":{"type":"integer"}}}`),
		Validate: func(raw json.RawMessage) error {
			var a struct {
				Source string `json:"source"`
			}
			if err := json.Unmarshal(raw, &a); err != nil {
				return err
			}
			if a.Source == "" {
				return fmt.Errorf("source is required")
			}
			return nil
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				Source string `json:"source"`
				Since  string `json:"since"`
				Lines  int    `json:"lines"`
			}
			_ = json.Unmarshal(raw, &a)
			src, ok := m.source(a.Source)
			if !ok {
				return nil, fmt.Errorf("unknown source %q", a.Source)
			}
			lines, err := m.querySource(ctx, src, a.Since, a.Lines)
			if err != nil {
				return nil, err
			}
			return map[string]any{"source": src.ID, "buckets": aggregate(errorLines(lines), 20)}, nil
		},
	}
}

func (m *Module) summaryTool() tool.Tool {
	return tool.Tool{
		Name: "logs.summary", Title: "日志摘要", Risk: tool.RiskRead,
		Desc:   "统计 access 日志的状态码、Top URL/IP、小时流量和 User-Agent；默认读尾部 4MiB",
		Schema: mustJSON(`{"type":"object","required":["source"],"properties":{"source":{"type":"string"},"window":{"type":"integer","description":"tail bytes, 2-8 MiB"}}}`),
		Validate: func(raw json.RawMessage) error {
			var a struct {
				Source string `json:"source"`
				Window int64  `json:"window"`
			}
			if err := json.Unmarshal(raw, &a); err != nil {
				return err
			}
			if a.Source == "" {
				return fmt.Errorf("source is required")
			}
			if a.Window < 0 || a.Window > maxAnalyticsWindow {
				return fmt.Errorf("window must be between 0 and %d", maxAnalyticsWindow)
			}
			return nil
		},
		Call: func(_ context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				Source string `json:"source"`
				Window int64  `json:"window"`
			}
			_ = json.Unmarshal(raw, &a)
			src, ok := m.source(a.Source)
			if !ok {
				return nil, fmt.Errorf("unknown source %q", a.Source)
			}
			return summarizeSource(src, a.Window)
		},
	}
}

func mustJSON(raw string) json.RawMessage { return json.RawMessage(raw) }
