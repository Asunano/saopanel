package agentcore

// sec.firewall is the agent's fixed v1 firewall write surface. The request is
// a closed JSON union: no shell, argv, arbitrary path or raw ufw option ever
// crosses this boundary. All privileged calls live in firewall_host.go.

import (
	"context"
	"errors"
	"path/filepath"

	"saopanel/internal/firewall"
	"saopanel/internal/paths"
	"saopanel/pkg/protocol"
)

const firewallTool = "sec.firewall"

func newFirewallManager(o Options) *firewall.Manager {
	stateRoot := o.DataDir
	if stateRoot == "" {
		stateRoot = paths.State()
	}
	fwState := filepath.Join(stateRoot, "security", "firewall")
	return firewall.New(firewall.Options{
		Host:     newAgentFirewallHost(fwState),
		Now:      o.Now,
		Hostname: "",
	})
}

func (a *Agent) execFirewallTool(ctx context.Context, id string, call *protocol.ToolCall) (protocol.Frame, bool) {
	if call == nil || call.Tool != firewallTool {
		return protocol.Frame{}, false
	}
	var req protocol.FirewallRequest
	if err := decodeStrict(call.Args, &req); err != nil {
		return securityFrame(id, false, "args_invalid", err.Error(), nil), true
	}
	if a.firewall == nil {
		return securityFrame(id, false, protocol.CodeFirewallUnavailable,
			"防火墙执行器未初始化", nil), true
	}
	res, err := a.dispatchFirewall(ctx, req)
	if err != nil {
		code := protocol.CodeFirewallUnavailable
		var coded interface{ Code() string }
		if errors.As(err, &coded) {
			code = coded.Code()
		}
		return securityFrame(id, false, code, err.Error(), nil), true
	}
	return securityFrame(id, true, "", "", res), true
}

func (a *Agent) dispatchFirewall(ctx context.Context, req protocol.FirewallRequest) (protocol.FirewallResult, error) {
	switch req.Op {
	case protocol.FirewallOpInspect:
		return a.firewall.Inspect(ctx)
	case protocol.FirewallOpPlan:
		return a.firewall.Plan(ctx, req)
	case protocol.FirewallOpSchedule:
		return a.firewall.Schedule(ctx, req)
	case protocol.FirewallOpGet:
		return a.firewall.Get(ctx, req.ChangeID)
	case protocol.FirewallOpUndo:
		return a.firewall.Undo(ctx, req.ChangeID)
	default:
		return protocol.FirewallResult{}, &firewall.Error{
			CodeName: "args_invalid", Msg: "未知的防火墙操作",
		}
	}
}
