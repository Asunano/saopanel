package database

import (
	"context"
	"encoding/json"
	"time"

	"saopanel/pkg/tool"
)

func (m *Module) statsTool() tool.Tool {
	return tool.Tool{
		Name: "database.stats", Title: "数据库概览",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 30 * time.Second,
		Desc:   "服务器、数据库和运行中服务器的数量；不返回 DSN 或密码",
		Schema: json.RawMessage(`{"type":"object","properties":{}}`),
		Validate: func(raw json.RawMessage) error {
			var in struct{}
			return decodeToolArgs(raw, &in)
		},
		Call: func(ctx context.Context, _ json.RawMessage) (any, error) {
			list, err := m.ListServers(ctx)
			if err != nil {
				return nil, err
			}
			databases, running := 0, 0
			for _, srv := range list.Servers {
				if srv.State == serverStateRunning {
					running++
				}
				if rows, err := m.servers.ListDatabases(ctx, srv.ID); err == nil {
					databases += len(rows)
				}
			}
			return map[string]any{
				"servers": list.Count, "running": running, "databases": databases,
			}, nil
		},
	}
}
