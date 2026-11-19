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
		Schema: mustJSON(`{"type":"object","properties":{}}`),
		Call: func(context.Context, json.RawMessage) (any, error) {
			return map[string]any{"sources": m.Sources()}, nil
		},
	}
}

func (m *Module) queryTool() tool.Tool {
	return tool.Tool{
		Name: "logs.query", Title: "查日志", Risk: tool.RiskRead,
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
			return map[string]any{"source": src.ID, "buckets": aggregate(lines, 20)}, nil
		},
	}
}

func mustJSON(raw string) json.RawMessage { return json.RawMessage(raw) }
