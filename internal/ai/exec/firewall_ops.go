package exec

// P1 WS-D4: advanced firewall operations. Every tool calls the agent's
// /v1/firewall/* routes directly through r.call; it never uses the legacy
// security-module protocol. Confirm phrases are validated here before an
// approval card or node call, so a mistyped phrase is an args_invalid 422.

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"saopanel/internal/firewallrules"
	"saopanel/internal/firewallstate"
	"saopanel/pkg/tool"
)

const (
	firewallTimeout     = 2 * time.Minute
	firewallBackendList = "ufw,iptables,ip6tables,firewalld,nftables"
	firewallBackendTail = "ufw, iptables, ip6tables, firewalld or nftables"
	firewallModeMsg     = "mode must be auto, ufw, iptables, ip6tables, firewalld or nftables"
	firewallTargetMsg   = "target must be ufw, iptables, ip6tables, firewalld or nftables"
)

func (r *Runner) firewallTools() []tool.Tool {
	return []tool.Tool{r.firewallExportTool(), r.firewallImportTool(),
		r.firewallTakeoverPreviewTool(), r.firewallTakeoverTool(),
		r.firewallForwardAddTool(), r.firewallForwardDeleteTool(),
		r.firewallToggleTool(true), r.firewallToggleTool(false),
		r.firewallPingTool(), r.firewallPersistTool(), r.firewallBackendTool()}
}

type firewallExportArgs struct {
	IncludeAll bool `json:"include_all,omitempty"`
}
type firewallForwardDeleteArgs struct {
	ID      string `json:"id"`
	Confirm string `json:"confirm"`
}

func firewallConfirm(got, want string) error {
	if strings.TrimSpace(got) != want {
		return fmt.Errorf("args_invalid: confirm must be %s", want)
	}
	return nil
}
func validFirewallBackend(b string) bool {
	return strings.Contains(","+firewallBackendList+",", ","+b+",")
}
func firewallBackendOpt(field, raw string, allowAuto bool) (string, error) {
	b := strings.ToLower(strings.TrimSpace(raw))
	if b == "" || validFirewallBackend(b) || (allowAuto && b == firewallstate.ModeAuto) {
		return b, nil
	}
	if allowAuto {
		return "", fmt.Errorf("args_invalid: %s must be auto, %s", field, firewallBackendTail)
	}
	return "", fmt.Errorf("args_invalid: %s must be %s", field, firewallBackendTail)
}
func firewallModeArg(raw string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode == "" || !firewallstate.ValidMode(mode) {
		return "", fmt.Errorf("args_invalid: %s", firewallModeMsg)
	}
	return mode, nil
}
func firewallTargetArg(raw string, required bool) (string, error) {
	target := strings.ToLower(strings.TrimSpace(raw))
	if target == "" && required {
		return "", fmt.Errorf("args_invalid: target is required")
	}
	if target != "" && !firewallrules.ValidTakeoverTarget(target) {
		return "", fmt.Errorf("args_invalid: %s", firewallTargetMsg)
	}
	return target, nil
}
func firewallGuardPorts(ports []int) error {
	if len(ports) > 8 {
		return fmt.Errorf("args_invalid: guard_ports must contain at most 8 ports")
	}
	for _, port := range ports {
		if port < 1 || port > 65535 {
			return fmt.Errorf("args_invalid: guard_ports must be between 1 and 65535")
		}
	}
	return nil
}
func firewallIDArg(raw string) (string, error) {
	id := strings.TrimSpace(raw)
	if id == "" {
		return "", fmt.Errorf("args_invalid: id is required")
	}
	if !firewallrules.ValidID(id) {
		return "", fmt.Errorf("args_invalid: id must be 16 lowercase hex characters")
	}
	return id, nil
}
func (r *Runner) firewallExportTool() tool.Tool {
	return tool.Tool{
		Name: "sec.firewall.export", Title: "导出防火墙文档", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "导出受管防火墙文档（GET /v1/firewall/export）；include_all=true 同时包含未管理规则。",
		Schema: json.RawMessage(`{"type":"object","properties":{"include_all":{"type":"boolean","description":"是否包含未管理规则"}}}`),
		Call: r.run("sec", "sec.firewall.export", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a firewallExportArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			path := "/v1/firewall/export"
			if a.IncludeAll {
				path += "?include_all=true"
			}
			out, err := r.call(ctx, "GET", path, nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}
func (r *Runner) firewallImportTool() tool.Tool {
	return tool.Tool{
		Name: "sec.firewall.import", Title: "导入防火墙文档", Risk: tool.RiskDestructive,
		Desc:   "导入受管防火墙文档（POST /v1/firewall/import）；format 必须是 saopanel-firewall/v1，confirm 必须为字面量 IMPORT FIREWALL RULES。",
		Schema: json.RawMessage(`{"type":"object","required":["format","confirm"],"properties":{"format":{"type":"string","enum":["saopanel-firewall/v1"]},"backend":{"type":"string","description":"管理后端，省略用当前后端"},"confirm":{"type":"string","enum":["IMPORT FIREWALL RULES"]},"include_unmanaged":{"type":"boolean"},"include_all":{"type":"boolean"},"adopt_unmanaged":{"type":"boolean"},"configured_mode":{"type":"string"},"exported_at":{"type":"string","format":"date-time"},"rules":{"type":"array","items":{"type":"object"}},"forwards":{"type":"array","items":{"type":"object"}},"settings":{"type":"object"}}}`),
		Call: r.run("sec", "sec.firewall.import", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var req firewallrules.ImportRequest
			if err := decodeArgs(raw, &req); err != nil {
				return nil, argsErr(err)
			}
			if err := firewallConfirm(req.Confirm, firewallrules.ConfirmImport); err != nil {
				return nil, err
			}
			if strings.TrimSpace(req.Format) != firewallrules.ImportFormat {
				return nil, fmt.Errorf("args_invalid: format must be %s", firewallrules.ImportFormat)
			}
			backend, err := firewallBackendOpt("backend", req.Backend, true)
			if err != nil {
				return nil, err
			}
			req.Format, req.Backend = firewallrules.ImportFormat, backend
			req.Confirm = firewallrules.ConfirmImport
			out, err := r.call(ctx, "POST", "/v1/firewall/import", req,
				approval("firewall.import", "destructive"), firewallTimeout)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}
func (r *Runner) firewallTakeoverPreviewTool() tool.Tool {
	return tool.Tool{
		Name: "sec.firewall.takeover.preview", Title: "防火墙接管预演", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "只读预演系统防火墙接管（POST /v1/firewall/takeover/preview）；target 可选，返回接管计划与阻塞项。",
		Schema: json.RawMessage(`{"type":"object","properties":{"target":{"type":"string","enum":["ufw","iptables","ip6tables","firewalld","nftables"]},"include_all":{"type":"boolean"},"guard_ports":{"type":"array","items":{"type":"integer","minimum":1,"maximum":65535}}}}`),
		Call: r.run("sec", "sec.firewall.takeover.preview", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var req firewallrules.TakeoverRequest
			if err := decodeArgs(raw, &req); err != nil {
				return nil, argsErr(err)
			}
			target, err := firewallTargetArg(req.Target, false)
			if err != nil {
				return nil, err
			}
			if err := firewallGuardPorts(req.GuardPorts); err != nil {
				return nil, err
			}
			req.Target, req.Confirm = target, ""
			out, err := r.call(ctx, "POST", "/v1/firewall/takeover/preview", req, nil, firewallTimeout)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}
func (r *Runner) firewallTakeoverTool() tool.Tool {
	return tool.Tool{
		Name: "sec.firewall.takeover", Title: "系统防火墙接管", Risk: tool.RiskDestructive,
		Desc:   "接管系统防火墙到指定 target（POST /v1/firewall/takeover）；confirm 必须是 \"TAKE OVER <target>\"（如 TAKE OVER ufw），先调用 sec.firewall.takeover.preview 确认。",
		Schema: json.RawMessage(`{"type":"object","required":["target","confirm"],"properties":{"target":{"type":"string","enum":["ufw","iptables","ip6tables","firewalld","nftables"]},"confirm":{"type":"string","enum":["TAKE OVER ufw","TAKE OVER iptables","TAKE OVER ip6tables","TAKE OVER firewalld","TAKE OVER nftables"]},"include_all":{"type":"boolean"},"guard_ports":{"type":"array","items":{"type":"integer","minimum":1,"maximum":65535}}}}`),
		Call: r.run("sec", "sec.firewall.takeover", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var req firewallrules.TakeoverRequest
			if err := decodeArgs(raw, &req); err != nil {
				return nil, argsErr(err)
			}
			target, err := firewallTargetArg(req.Target, true)
			if err != nil {
				return nil, err
			}
			phrase := firewallrules.TakeoverPhrase(target)
			if err := firewallConfirm(req.Confirm, phrase); err != nil {
				return nil, err
			}
			if err := firewallGuardPorts(req.GuardPorts); err != nil {
				return nil, err
			}
			req.Target, req.Confirm = target, phrase
			out, err := r.call(ctx, "POST", "/v1/firewall/takeover", req,
				approval("firewall.takeover", "destructive"), firewallTimeout)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}
func (r *Runner) firewallForwardAddTool() tool.Tool {
	return tool.Tool{
		Name: "sec.firewall.forward.add", Title: "添加端口转发", Risk: tool.RiskWrite,
		Desc:   "添加受管 DNAT 转发（POST /v1/firewall/forwards），仅支持 iptables、ip6tables 或 nftables。",
		Schema: json.RawMessage(`{"type":"object","required":["backend","protocol","public_port","destination_ip","destination_port"],"properties":{"backend":{"type":"string","enum":["iptables","ip6tables","nftables"]},"family":{"type":"string","enum":["ipv4","ipv6"]},"protocol":{"type":"string","enum":["tcp","udp"]},"public_port":{"type":"integer","minimum":1,"maximum":65535},"destination_ip":{"type":"string"},"destination_port":{"type":"integer","minimum":1,"maximum":65535},"forward_rule":{"type":"boolean"},"note":{"type":"string"}}}`),
		Call: r.run("sec", "sec.firewall.forward.add", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var req firewallrules.AddForwardRequest
			if err := decodeArgs(raw, &req); err != nil {
				return nil, argsErr(err)
			}
			if err := validateForwardAdd(&req); err != nil {
				return nil, err
			}
			out, err := r.call(ctx, "POST", "/v1/firewall/forwards", req,
				approval("firewall.forward.add", "write"), firewallTimeout)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}
func validateForwardAdd(req *firewallrules.AddForwardRequest) error {
	req.Backend = strings.ToLower(strings.TrimSpace(req.Backend))
	switch req.Backend {
	case "iptables", "ip6tables", "nftables":
	default:
		return fmt.Errorf("args_invalid: backend must be iptables, ip6tables or nftables")
	}
	req.Family = strings.ToLower(strings.TrimSpace(req.Family))
	if req.Family != "" && req.Family != "ipv4" && req.Family != "ipv6" {
		return fmt.Errorf("args_invalid: family must be ipv4 or ipv6")
	}
	req.Protocol = strings.ToLower(strings.TrimSpace(req.Protocol))
	if req.Protocol != "tcp" && req.Protocol != "udp" {
		return fmt.Errorf("args_invalid: protocol must be tcp or udp")
	}
	if req.PublicPort < 1 || req.PublicPort > 65535 {
		return fmt.Errorf("args_invalid: public_port must be between 1 and 65535")
	}
	if req.DestinationPort < 1 || req.DestinationPort > 65535 {
		return fmt.Errorf("args_invalid: destination_port must be between 1 and 65535")
	}
	ip := strings.TrimSpace(req.DestinationIP)
	if ip == "" {
		return fmt.Errorf("args_invalid: destination_ip is required")
	}
	if net.ParseIP(ip) == nil {
		return fmt.Errorf("args_invalid: destination_ip must be an IP address")
	}
	req.DestinationIP = ip
	return nil
}
func (r *Runner) firewallForwardDeleteTool() tool.Tool {
	return tool.Tool{
		Name: "sec.firewall.forward.delete", Title: "删除端口转发", Risk: tool.RiskDestructive,
		Desc:   "按 16 位小写十六进制标记 id 删除受管 DNAT 转发（DELETE /v1/firewall/forwards/{id}?confirm={id}）；confirm 必须等于 id。",
		Schema: json.RawMessage(`{"type":"object","required":["id","confirm"],"properties":{"id":{"type":"string","description":"16 位小写十六进制标记 id"},"confirm":{"type":"string","description":"必须等于 id"}}}`),
		Call: r.run("sec", "sec.firewall.forward.delete", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a firewallForwardDeleteArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			id, err := firewallIDArg(a.ID)
			if err != nil {
				return nil, err
			}
			if err := firewallConfirm(a.Confirm, id); err != nil {
				return nil, err
			}
			path := "/v1/firewall/forwards/" + id + "?confirm=" + url.QueryEscape(id)
			out, err := r.call(ctx, "DELETE", path, nil,
				approval("firewall.forward.delete", "destructive"), firewallTimeout)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}
func (r *Runner) firewallToggleTool(enable bool) tool.Tool {
	name, title, phrase, toolID := "sec.firewall.enable", "启用防火墙", firewallrules.ConfirmEnable, "firewall.enable"
	path, action := "/v1/firewall/enable", "启用 UFW"
	if !enable {
		name, title, phrase, toolID = "sec.firewall.disable", "停用防火墙", firewallrules.ConfirmDisable, "firewall.disable"
		path, action = "/v1/firewall/disable", "停用 UFW"
	}
	return tool.Tool{
		Name: name, Title: title, Risk: tool.RiskDestructive,
		Desc:   action + "（POST " + path + "）；confirm 必须为 " + phrase + "，agent 保留 SSH 守卫。",
		Schema: json.RawMessage(`{"type":"object","required":["confirm"],"properties":{"confirm":{"type":"string","enum":["` + phrase + `"]},"backend":{"type":"string","enum":["auto","ufw","iptables","ip6tables","firewalld","nftables"]},"guard_ports":{"type":"array","items":{"type":"integer","minimum":1,"maximum":65535}}}}`),
		Call: r.run("sec", name, func(ctx context.Context, raw json.RawMessage) (any, error) {
			var req firewallrules.ToggleRequest
			if err := decodeArgs(raw, &req); err != nil {
				return nil, argsErr(err)
			}
			if err := firewallConfirm(req.Confirm, phrase); err != nil {
				return nil, err
			}
			backend, err := firewallBackendOpt("backend", req.Backend, true)
			if err != nil {
				return nil, err
			}
			if err := firewallGuardPorts(req.GuardPorts); err != nil {
				return nil, err
			}
			req.Backend, req.Confirm = backend, phrase
			out, err := r.call(ctx, "POST", path, req, approval(toolID, "destructive"), firewallTimeout)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}
func (r *Runner) firewallPingTool() tool.Tool {
	return tool.Tool{
		Name: "sec.firewall.ping", Title: "切换 ICMP Ping", Risk: tool.RiskWrite,
		Desc:   "切换是否响应 ICMP echo 并持久化 sysctl（POST /v1/firewall/ping）。",
		Schema: json.RawMessage(`{"type":"object","required":["enabled"],"properties":{"enabled":{"type":"boolean","description":"true 允许 ping，false 禁止 ping"}}}`),
		Call: r.run("sec", "sec.firewall.ping", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var req firewallrules.PingRequest
			if err := decodeArgs(raw, &req); err != nil {
				return nil, argsErr(err)
			}
			if req.Enabled == nil {
				return nil, fmt.Errorf("args_invalid: enabled is required")
			}
			out, err := r.call(ctx, "POST", "/v1/firewall/ping", req,
				approval("firewall.ping", "write"), firewallTimeout)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}
func (r *Runner) firewallPersistTool() tool.Tool {
	return tool.Tool{
		Name: "sec.firewall.persist", Title: "保存防火墙规则", Risk: tool.RiskWrite,
		Desc:   "保存当前活动防火墙规则集（POST /v1/firewall/persist）；backend 省略时使用当前管理后端。",
		Schema: json.RawMessage(`{"type":"object","properties":{"backend":{"type":"string","enum":["auto","ufw","iptables","ip6tables","firewalld","nftables"]}}}`),
		Call: r.run("sec", "sec.firewall.persist", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var req firewallrules.PersistRequest
			if err := decodeArgs(raw, &req); err != nil {
				return nil, argsErr(err)
			}
			backend, err := firewallBackendOpt("backend", req.Backend, true)
			if err != nil {
				return nil, err
			}
			req.Backend = backend
			out, err := r.call(ctx, "POST", "/v1/firewall/persist", req,
				approval("firewall.persist", "write"), firewallTimeout)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}
func (r *Runner) firewallBackendTool() tool.Tool {
	return tool.Tool{
		Name: "sec.firewall.backend", Title: "切换防火墙管理后端", Risk: tool.RiskWrite,
		Desc:   "只切换面板写入目标，不启用/停用/接管系统防火墙（POST /v1/firewall/backend/switch）。",
		Schema: json.RawMessage(`{"type":"object","required":["mode"],"properties":{"mode":{"type":"string","enum":["auto","ufw","iptables","ip6tables","firewalld","nftables"]}}}`),
		Call: r.run("sec", "sec.firewall.backend", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var req firewallrules.BackendSwitchRequest
			if err := decodeArgs(raw, &req); err != nil {
				return nil, argsErr(err)
			}
			mode, err := firewallModeArg(req.Mode)
			if err != nil {
				return nil, err
			}
			req.Mode = mode
			out, err := r.call(ctx, "POST", "/v1/firewall/backend/switch", req,
				approval("firewall.backend.switch", "write"), firewallTimeout)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}
