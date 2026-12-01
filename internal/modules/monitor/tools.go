package monitor

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"time"

	"saopanel/internal/core/approval"
	"saopanel/internal/metrics"
	"saopanel/pkg/tool"
)

type historyArgs struct {
	Node  string `json:"node,omitempty"`
	Range string `json:"range,omitempty"`
	Step  string `json:"step,omitempty"`
}

type alertsListArgs struct {
	Node   string `json:"node,omitempty"`
	Status string `json:"status,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

type ruleIDArgs struct {
	ID      string `json:"id"`
	Confirm string `json:"confirm,omitempty"`
}

func (m *Module) Tools() []tool.Tool {
	return []tool.Tool{
		{
			Name: "monitor.history", Title: "监控历史",
			Desc: "读取 1h/24h/7d 的降采样 CPU、内存、磁盘、负载与网络历史",
			Risk: tool.RiskRead, Idempotent: true, Timeout: 10 * time.Second,
			Schema: toolSchema(`"node":{"type":"string","maxLength":128},` +
				`"range":{"type":"string","enum":["1h","24h","7d"]},` +
				`"step":{"type":"string","maxLength":8}`),
			Call: m.toolHistory,
		},
		{
			Name: "monitor.alerts.list", Title: "告警与通知",
			Desc: "列出告警规则、事件和通知渠道（只读）",
			Risk: tool.RiskRead, Idempotent: true, Timeout: 10 * time.Second,
			Schema: toolSchema(`"node":{"type":"string","maxLength":128},` +
				`"status":{"type":"string","enum":["all","firing","acknowledged","resolved","closed"]},` +
				`"limit":{"type":"integer","minimum":1,"maximum":500}`),
			Call: m.toolAlertsList,
		},
		{
			Name: "monitor.alert_create", Title: "创建告警规则",
			Desc: "创建阈值告警；持续 duration_sec 才触发，写入需审批",
			Risk: tool.RiskWrite, Timeout: 10 * time.Second,
			Schema: toolSchema(`"name":{"type":"string","minLength":1,"maxLength":80},`+
				`"node_id":{"type":"string","maxLength":128},`+
				`"metric":{"type":"string","enum":["cpu","mem","disk","load1","load5","load15"]},`+
				`"operator":{"type":"string","enum":["gt","gte","lt","lte"]},`+
				`"threshold":{"type":"number"},`+
				`"duration_sec":{"type":"integer","minimum":0,"maximum":86400},`+
				`"severity":{"type":"string","enum":["info","warning","critical"]},`+
				`"channel_ids":{"type":"array","maxItems":20,"items":{"type":"string"}},`+
				`"enabled":{"type":"boolean"}`, "name", "metric", "operator", "threshold"),
			Call: m.toolAlertCreate,
		},
		{
			Name: "monitor.alert_delete", Title: "删除告警规则",
			Desc: "删除规则；必须输入规则名称确认",
			Risk: tool.RiskDestructive, Timeout: 10 * time.Second,
			Schema: toolSchema(`"id":{"type":"string","minLength":1,"maxLength":64},`+
				`"confirm":{"type":"string","minLength":1,"maxLength":80}`, "id", "confirm"),
			Call: m.toolAlertDelete,
		},
		{
			Name: "monitor.alert_ack", Title: "确认告警",
			Desc: "确认一条 firing 告警；关闭由人工页面完成",
			Risk: tool.RiskWrite, Timeout: 10 * time.Second,
			Schema: toolSchema(`"id":{"type":"string","minLength":1,"maxLength":64}`, "id"),
			Call:   m.toolAlertAck,
		},
	}
}

func (m *Module) toolHistory(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := m.toolGate(ctx); err != nil {
		return nil, err
	}
	var in historyArgs
	if err := decodeTool(raw, &in); err != nil {
		return nil, err
	}
	return m.queryHistory(ctx, in.Node, in.Range, in.Step)
}

func (m *Module) toolAlertsList(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := m.toolGate(ctx); err != nil {
		return nil, err
	}
	if err := m.ready(); err != nil {
		return nil, err
	}
	var in alertsListArgs
	if err := decodeTool(raw, &in); err != nil {
		return nil, err
	}
	rules, err := m.store.ListRules(ctx)
	if err != nil {
		return nil, err
	}
	events, err := m.store.ListEvents(ctx, in.Status, in.Node, in.Limit)
	if err != nil {
		return nil, err
	}
	channels, err := m.store.ListChannels(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"rules": rules, "events": events, "channels": channels,
		"rule_count": len(rules), "event_count": len(events), "channel_count": len(channels),
	}, nil
}

func (m *Module) toolAlertCreate(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := m.toolGate(ctx); err != nil {
		return nil, err
	}
	if err := m.ready(); err != nil {
		return nil, err
	}
	var in metrics.RuleInput
	if err := decodeTool(raw, &in); err != nil {
		return nil, err
	}
	return m.store.CreateRule(ctx, in, m.deps.Now().Unix())
}

func (m *Module) toolAlertDelete(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := m.toolGate(ctx); err != nil {
		return nil, err
	}
	if err := m.ready(); err != nil {
		return nil, err
	}
	var in ruleIDArgs
	if err := decodeTool(raw, &in); err != nil {
		return nil, err
	}
	rule, err := m.store.GetRule(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Confirm) != rule.Name && in.Confirm != rule.ID {
		return nil, metrics.CodeError("monitor_confirm_invalid", "confirm 必须等于规则名称")
	}
	return map[string]any{"deleted": true, "id": in.ID}, m.store.DeleteRule(ctx, in.ID)
}

func (m *Module) toolAlertAck(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := m.toolGate(ctx); err != nil {
		return nil, err
	}
	if err := m.ready(); err != nil {
		return nil, err
	}
	var in ruleIDArgs
	if err := decodeTool(raw, &in); err != nil {
		return nil, err
	}
	return m.store.AckEvent(ctx, in.ID, m.deps.Now().Unix())
}

func (m *Module) toolGate(ctx context.Context) error {
	switch approval.RoleFrom(ctx) {
	case "", "admin":
		return nil
	default:
		return metrics.CodeError(codeAdminRequired, "administrator role required")
	}
}

func decodeTool(raw json.RawMessage, dst any) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return metrics.CodeError(codeBadRequest, err.Error())
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return metrics.CodeError(codeBadRequest, "请求包含多余 JSON 值")
		}
		return metrics.CodeError(codeBadRequest, err.Error())
	}
	return nil
}

func toolSchema(properties string, required ...string) json.RawMessage {
	if required == nil {
		required = []string{}
	}
	req, _ := json.Marshal(required)
	return json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{` +
		properties + `},"required":` + string(req) + `}`)
}
