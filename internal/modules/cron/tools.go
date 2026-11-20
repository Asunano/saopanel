package cron

// One read-only tool: the assistant can say what is scheduled and when it last
// ran. Creating a task is a write with consequences on a timer; it stays a human
// action in the UI until the approval path covers scheduled work too.

import (
	"context"
	"encoding/json"

	"saopanel/pkg/tool"
)

func (m *Module) listTool() tool.Tool {
	return tool.Tool{
		Name: "cron.list", Title: "列出计划任务", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "列出计划任务、下次运行时间与上次结果",
		Schema: json.RawMessage(`{"type":"object","properties":{}}`),
		Call: func(ctx context.Context, _ json.RawMessage) (any, error) {
			return m.List(ctx)
		},
	}
}
