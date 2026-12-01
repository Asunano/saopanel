package security

// Write and supporting read tools for the security center. Every firewall
// rule still goes through the existing plan/schedule/undo flow: the panel
// never builds a ufw command, and the 60-second delayed apply remains.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"saopanel/internal/core/approval"
	"saopanel/pkg/protocol"
	"saopanel/pkg/tool"
)

type firewallRuleArgs struct {
	Action  string `json:"action,omitempty"`
	Proto   string `json:"proto"`
	Port    int    `json:"port"`
	Source  string `json:"source"`
	Confirm string `json:"confirm,omitempty"`
}

type firewallChangeArgs struct {
	ChangeID string `json:"change_id"`
}

type firewallDeleteArgs struct {
	ChangeID string `json:"change_id"`
	Confirm  string `json:"confirm"`
}

type loginsArgs struct {
	Limit int `json:"limit,omitempty"`
}

func decodeSecurityToolArgs(raw json.RawMessage, dst any) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("extra JSON value")
		}
		return err
	}
	return nil
}

func (m *Module) extraTools() []tool.Tool {
	return []tool.Tool{
		m.firewallRuleTool("allow"), m.firewallRuleTool("deny"),
		m.firewallPlanTool(), m.firewallRulesTool(), m.firewallChangeTool(),
		m.firewallDeleteTool(), m.sshHardenPlanTool(), m.sshHardenTool(),
		m.loginsTool(), m.twoFactorTool(),
	}
}

func (m *Module) firewallRulesTool() tool.Tool {
	return tool.Tool{
		Name: "sec.firewall.rules", Title: "防火墙受管规则",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 30 * time.Second,
		Desc:   "列出带 saopanel 标记的 ufw 规则和主机名",
		Schema: json.RawMessage(`{"type":"object","properties":{}}`),
		Validate: func(raw json.RawMessage) error {
			var in struct{}
			return decodeSecurityToolArgs(raw, &in)
		},
		Call: func(ctx context.Context, _ json.RawMessage) (any, error) {
			if err := m.toolGate(ctx); err != nil {
				return nil, err
			}
			return m.FirewallRules(ctx)
		},
	}
}

func (m *Module) firewallPlanTool() tool.Tool {
	return tool.Tool{
		Name: "sec.firewall.plan", Title: "防火墙规则预演",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 60 * time.Second,
		Desc:   "对 allow/deny 规则做 agent 侧预演并返回主机名；不写规则",
		Schema: firewallPlanSchema(),
		Validate: func(raw json.RawMessage) error {
			var in firewallRuleArgs
			if err := decodeSecurityToolArgs(raw, &in); err != nil {
				return err
			}
			if in.Proto == "" || in.Port <= 0 {
				return errors.New("proto and port are required")
			}
			if action := strings.TrimSpace(in.Action); action != "" && action != "allow" && action != "deny" {
				return errors.New("action must be allow or deny")
			}
			return nil
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := m.toolGate(ctx); err != nil {
				return nil, err
			}
			var in firewallRuleArgs
			if err := decodeSecurityToolArgs(raw, &in); err != nil {
				return nil, err
			}
			action := strings.TrimSpace(in.Action)
			if action == "" {
				action = "allow"
			}
			input := FirewallRuleInput{Action: action, Proto: in.Proto, Port: in.Port, Source: in.Source}
			return m.FirewallPlan(ctx, input, approval.ActorFrom(ctx))
		},
	}
}

func (m *Module) firewallRuleTool(action string) tool.Tool {
	title := "放行防火墙端口"
	if action == "deny" {
		title = "拒绝防火墙端口"
	}
	return tool.Tool{
		Name: "sec.firewall." + action, Title: title,
		Risk: tool.RiskWrite, Idempotent: false, Timeout: 2 * time.Minute,
		Desc:   "预演并调度一条受管规则；confirm 必须等于预演返回的主机名",
		Schema: firewallRuleSchema(true),
		Validate: func(raw json.RawMessage) error {
			var in firewallRuleArgs
			if err := decodeSecurityToolArgs(raw, &in); err != nil {
				return err
			}
			if in.Proto == "" || in.Port <= 0 || strings.TrimSpace(in.Confirm) == "" {
				return errors.New("proto, port and confirm are required")
			}
			return nil
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := m.toolGate(ctx); err != nil {
				return nil, err
			}
			var in firewallRuleArgs
			if err := decodeSecurityToolArgs(raw, &in); err != nil {
				return nil, err
			}
			input := FirewallRuleInput{
				Action: action, Proto: in.Proto, Port: in.Port,
				Source: in.Source, Confirm: in.Confirm,
			}
			plan, err := m.FirewallPlan(ctx, input, approval.ActorFrom(ctx))
			if err != nil {
				return nil, err
			}
			if plan.Plan == nil || plan.Plan.PlanToken == "" {
				return nil, coded(CodeAgentUnavailable, "agent 预演结果缺少调度令牌")
			}
			input.PlanToken = plan.Plan.PlanToken
			return m.ScheduleFirewall(ctx, input, approval.ActorFrom(ctx))
		},
	}
}

func (m *Module) firewallChangeTool() tool.Tool {
	return tool.Tool{
		Name: "sec.firewall.change", Title: "防火墙变更状态",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 30 * time.Second,
		Schema: json.RawMessage(`{"type":"object","required":["change_id"],
			"properties":{"change_id":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error {
			var in firewallChangeArgs
			if err := decodeSecurityToolArgs(raw, &in); err != nil {
				return err
			}
			if strings.TrimSpace(in.ChangeID) == "" {
				return errors.New("change_id is required")
			}
			return nil
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := m.toolGate(ctx); err != nil {
				return nil, err
			}
			var in firewallChangeArgs
			if err := decodeSecurityToolArgs(raw, &in); err != nil {
				return nil, err
			}
			return m.FirewallChange(ctx, in.ChangeID, approval.ActorFrom(ctx))
		},
	}
}

func (m *Module) firewallDeleteTool() tool.Tool {
	return tool.Tool{
		Name: "sec.firewall.delete_rule", Title: "删除防火墙受管规则",
		Risk: tool.RiskDestructive, Idempotent: false, Timeout: 90 * time.Second,
		Desc: "按 change_id 取消 pending 或删除已应用的受管规则；confirm 必须等于 change_id",
		Schema: json.RawMessage(`{"type":"object","required":["change_id","confirm"],
			"properties":{"change_id":{"type":"string"},"confirm":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error {
			var in firewallDeleteArgs
			if err := decodeSecurityToolArgs(raw, &in); err != nil {
				return err
			}
			if strings.TrimSpace(in.ChangeID) == "" || strings.TrimSpace(in.Confirm) == "" {
				return errors.New("change_id and confirm are required")
			}
			return nil
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := m.toolGate(ctx); err != nil {
				return nil, err
			}
			var in firewallDeleteArgs
			if err := decodeSecurityToolArgs(raw, &in); err != nil {
				return nil, err
			}
			if strings.TrimSpace(in.Confirm) != strings.TrimSpace(in.ChangeID) {
				return nil, coded(protocol.CodeFirewallConfirmInvalid,
					"confirm must equal change_id")
			}
			return m.UndoFirewall(ctx, in.ChangeID, approval.ActorFrom(ctx))
		},
	}
}

func (m *Module) sshHardenPlanTool() tool.Tool {
	return tool.Tool{
		Name: "sec.ssh.harden.plan", Title: "SSH 加固预演",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 2 * time.Minute,
		Desc:     "只读预演：端口、禁 root、禁密码登录、管理用户；不写 sshd",
		Schema:   sshHardenSchema(false),
		Validate: func(raw json.RawMessage) error { return validateSSHToolArgs(raw) },
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := m.toolGate(ctx); err != nil {
				return nil, err
			}
			var in SSHHardenInput
			if err := decodeSecurityToolArgs(raw, &in); err != nil {
				return nil, err
			}
			return m.HardenSSH(ctx, in, true, approval.ActorFrom(ctx))
		},
	}
}

func (m *Module) sshHardenTool() tool.Tool {
	return tool.Tool{
		Name: "sec.ssh.harden", Title: "应用 SSH 加固",
		Risk: tool.RiskDestructive, Idempotent: false, Timeout: 3 * time.Minute,
		Desc:     "应用预演过的 SSH 加固；confirm 必须等于 agent 报告的主机名",
		Schema:   sshHardenSchema(true),
		Validate: func(raw json.RawMessage) error { return validateSSHToolArgs(raw) },
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := m.toolGate(ctx); err != nil {
				return nil, err
			}
			var in SSHHardenInput
			if err := decodeSecurityToolArgs(raw, &in); err != nil {
				return nil, err
			}
			if strings.TrimSpace(in.Confirm) == "" {
				return nil, coded(CodeConfirmInvalid, "应用 SSH 加固需要输入主机名确认")
			}
			return m.HardenSSH(ctx, in, false, approval.ActorFrom(ctx))
		},
	}
}

func (m *Module) loginsTool() tool.Tool {
	return tool.Tool{
		Name: "sec.logins", Title: "最近登录记录",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 15 * time.Second,
		Desc:   "最近的管理员会话（不含 token/hash），默认 20 条、最多 100 条",
		Schema: json.RawMessage(`{"type":"object","properties":{"limit":{"type":"integer"}}}`),
		Validate: func(raw json.RawMessage) error {
			var in loginsArgs
			return decodeSecurityToolArgs(raw, &in)
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := m.toolGate(ctx); err != nil {
				return nil, err
			}
			var in loginsArgs
			if err := decodeSecurityToolArgs(raw, &in); err != nil {
				return nil, err
			}
			return m.LoginRecords(ctx, in.Limit)
		},
	}
}

func (m *Module) twoFactorTool() tool.Tool {
	return tool.Tool{
		Name: "sec.2fa.status", Title: "两步验证状态",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 10 * time.Second,
		Schema: json.RawMessage(`{"type":"object","properties":{}}`),
		Validate: func(raw json.RawMessage) error {
			var in struct{}
			return decodeSecurityToolArgs(raw, &in)
		},
		Call: func(ctx context.Context, _ json.RawMessage) (any, error) {
			if err := m.toolGate(ctx); err != nil {
				return nil, err
			}
			return m.twoFactor(ctx), nil
		},
	}
}

func firewallRuleSchema(confirm bool) json.RawMessage {
	required := `"proto","port"`
	if confirm {
		required = `"proto","port","confirm"`
	}
	return json.RawMessage(`{"type":"object","required":[` + required + `],
		"properties":{"proto":{"type":"string","enum":["tcp","udp"]},
		"port":{"type":"integer","minimum":1,"maximum":65535},
		"source":{"type":"string"},"confirm":{"type":"string"}}}`)
}

func firewallPlanSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","required":["proto","port"],
		"properties":{"action":{"type":"string","enum":["allow","deny"]},
		"proto":{"type":"string","enum":["tcp","udp"]},
		"port":{"type":"integer","minimum":1,"maximum":65535},
		"source":{"type":"string"}}}`)
}

func sshHardenSchema(confirm bool) json.RawMessage {
	required := `"port"`
	if confirm {
		required = `"port","confirm"`
	}
	return json.RawMessage(`{"type":"object","required":[` + required + `],
		"properties":{"port":{"type":"integer","minimum":1,"maximum":65535},
		"disable_root":{"type":"boolean"},"disable_password":{"type":"boolean"},
		"admin_user":{"type":"string"},"confirm":{"type":"string"}}}`)
}

func validateSSHToolArgs(raw json.RawMessage) error {
	var in SSHHardenInput
	if err := decodeSecurityToolArgs(raw, &in); err != nil {
		return err
	}
	if in.Port <= 0 || in.Port > 65535 {
		return errors.New("port must be 1..65535")
	}
	return nil
}
