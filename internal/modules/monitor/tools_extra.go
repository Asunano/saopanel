package monitor

import (
	"encoding/json"
	"time"

	"saopanel/internal/metrics"
	"saopanel/pkg/tool"
)

const ruleInputProps = `"name":{"type":"string","minLength":1,"maxLength":80},` +
	`"node_id":{"type":"string","maxLength":128},` +
	`"metric":{"type":"string","enum":["cpu","mem","disk","load1","load5","load15"]},` +
	`"operator":{"type":"string","enum":["gt","gte","lt","lte"]},` +
	`"threshold":{"type":"number"},` +
	`"duration_sec":{"type":"integer","minimum":0,"maximum":86400},` +
	`"severity":{"type":"string","enum":["info","warning","critical"]},` +
	`"channel_ids":{"type":"array","maxItems":20,"items":{"type":"string"}},` +
	`"enabled":{"type":"boolean"}`

const channelInputProps = `"name":{"type":"string","minLength":1,"maxLength":80},` +
	`"kind":{"type":"string","enum":["webhook"]},` +
	`"url":{"type":"string","minLength":1,"maxLength":2048},` +
	`"enabled":{"type":"boolean"}`

const channelUpdateProps = `"name":{"type":"string","minLength":1,"maxLength":80},` +
	`"kind":{"type":"string","enum":["webhook"]},` +
	`"url":{"type":"string","maxLength":2048},` +
	`"enabled":{"type":"boolean"}`

// extraTools adds live overview, rule updates and notification channel CRUD
// on top of the v1 five monitor tools.
func (m *Module) extraTools() []tool.Tool {
	return []tool.Tool{
		m.overviewTool(), m.ruleUpdateTool(), m.channelsTool(),
		m.channelCreateTool(), m.channelUpdateTool(),
		m.channelDeleteTool(), m.channelTestTool(),
	}
}

func (m *Module) overviewTool() tool.Tool {
	return tool.Tool{
		Name: "monitor.overview", Title: "实时监控概览",
		Desc: "读取实时 CPU、内存、磁盘、负载、网络概览与节点快照",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 10 * time.Second,
		Schema: toolSchema(``),
		Validate: func(raw json.RawMessage) error {
			var in struct{}
			return decodeTool(raw, &in)
		},
		Call: m.toolOverview,
	}
}

func (m *Module) ruleUpdateTool() tool.Tool {
	return tool.Tool{
		Name: "monitor.rule_update", Title: "更新告警规则",
		Desc: "更新阈值告警规则的名称、指标、阈值、持续时长、级别、渠道与启用状态，写入需审批",
		Risk: tool.RiskWrite, Timeout: 10 * time.Second,
		Schema: toolSchema(`"id":{"type":"string","minLength":1,"maxLength":64},`+
			ruleInputProps, "id", "name", "metric", "operator", "threshold"),
		Validate: func(raw json.RawMessage) error {
			var in ruleUpdateArgs
			if err := decodeTool(raw, &in); err != nil {
				return err
			}
			return validateRuleUpdateArgs(&in)
		},
		Call: m.toolRuleUpdate,
	}
}

func (m *Module) channelsTool() tool.Tool {
	return tool.Tool{
		Name: "monitor.channels", Title: "通知渠道列表",
		Desc: "列出通知渠道配置，webhook 地址中的敏感信息已掩码",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 10 * time.Second,
		Schema: toolSchema(``),
		Validate: func(raw json.RawMessage) error {
			var in struct{}
			return decodeTool(raw, &in)
		},
		Call: m.toolChannels,
	}
}

func (m *Module) channelCreateTool() tool.Tool {
	return tool.Tool{
		Name: "monitor.channel_create", Title: "创建通知渠道",
		Desc: "创建 webhook 通知渠道；URL 必须 HTTPS（HTTP 仅限 loopback 测试地址），写入需审批",
		Risk: tool.RiskWrite, Timeout: 10 * time.Second,
		Schema: toolSchema(channelInputProps, "name", "url"),
		Validate: func(raw json.RawMessage) error {
			var in metrics.ChannelInput
			if err := decodeTool(raw, &in); err != nil {
				return err
			}
			return metrics.NormalizeChannelInput(&in)
		},
		Call: m.toolChannelCreate,
	}
}

func (m *Module) channelUpdateTool() tool.Tool {
	return tool.Tool{
		Name: "monitor.channel_update", Title: "更新通知渠道",
		Desc: "更新 webhook 通知渠道的名称、URL 与启用状态；URL 留空或传当前掩码值保留原地址，写入需审批",
		Risk: tool.RiskWrite, Timeout: 10 * time.Second,
		Schema: toolSchema(`"id":{"type":"string","minLength":1,"maxLength":64},`+
			channelUpdateProps, "id", "name"),
		Validate: func(raw json.RawMessage) error {
			var in channelUpdateArgs
			if err := decodeTool(raw, &in); err != nil {
				return err
			}
			return validateChannelUpdateArgs(&in)
		},
		Call: m.toolChannelUpdate,
	}
}

func (m *Module) channelDeleteTool() tool.Tool {
	return tool.Tool{
		Name: "monitor.channel_delete", Title: "删除通知渠道",
		Desc: "删除通知渠道；必须输入渠道名称确认",
		Risk: tool.RiskDestructive, Timeout: 10 * time.Second,
		Schema: toolSchema(`"id":{"type":"string","minLength":1,"maxLength":64},`+
			`"confirm":{"type":"string","minLength":1,"maxLength":80}`, "id", "confirm"),
		Validate: func(raw json.RawMessage) error {
			var in channelDeleteArgs
			if err := decodeTool(raw, &in); err != nil {
				return err
			}
			return validateChannelDeleteArgs(&in)
		},
		Call: m.toolChannelDelete,
	}
}

func (m *Module) channelTestTool() tool.Tool {
	return tool.Tool{
		Name: "monitor.channel_test", Title: "测试通知渠道",
		Desc: "向指定通知渠道发送一条测试 webhook 通知，写入需审批",
		Risk: tool.RiskWrite, Timeout: 20 * time.Second,
		Schema: toolSchema(`"id":{"type":"string","minLength":1,"maxLength":64}`, "id"),
		Validate: func(raw json.RawMessage) error {
			var in channelIDArgs
			if err := decodeTool(raw, &in); err != nil {
				return err
			}
			_, err := normalizeChannelID(in.ID)
			return err
		},
		Call: m.toolChannelTest,
	}
}
