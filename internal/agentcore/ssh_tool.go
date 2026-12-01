package agentcore

// The SSH hardening tool is the agent's fixed write surface for /etc/ssh. The
// panel sends one typed request; this file only decodes that request and calls
// the hardening manager. There is no shell, argv, arbitrary path or key upload
// anywhere on this path.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"path/filepath"

	"saopanel/internal/paths"
	"saopanel/internal/sshdharden"
	"saopanel/pkg/protocol"
)

const sshHardenTool = "sec.ssh.harden"

func newSSHHardener(o Options) *sshdharden.Manager {
	stateRoot := o.DataDir
	if stateRoot == "" {
		stateRoot = paths.State()
	}
	return sshdharden.New(sshdharden.Options{
		Root:     "/etc/ssh",
		StateDir: filepath.Join(stateRoot, "security", "ssh"),
		Host: &agentSSHHost{
			backupRoot: filepath.Join(stateRoot, "security", "ssh", "backups"),
		},
		LookPath: exec.LookPath,
	})
}

func (a *Agent) execSecurityTool(ctx context.Context, id string, call *protocol.ToolCall) (protocol.Frame, bool) {
	if call == nil {
		return protocol.Frame{}, false
	}
	if call.Tool == firewallTool {
		return a.execFirewallTool(ctx, id, call)
	}
	if call.Tool != sshHardenTool {
		return protocol.Frame{}, false
	}
	var req protocol.SSHHardenRequest
	if err := decodeStrict(call.Args, &req); err != nil {
		return securityFrame(id, false, "args_invalid", err.Error(), nil), true
	}
	if a.ssh == nil {
		return securityFrame(id, false, protocol.CodeSSHUnavailable,
			"SSH 加固执行器未初始化", nil), true
	}
	res, err := a.ssh.Harden(ctx, req)
	if err != nil {
		code := protocol.CodeSSHUnavailable
		var coded interface{ Code() string }
		if errors.As(err, &coded) {
			code = coded.Code()
		}
		var withResult interface {
			Result() protocol.SSHHardenResult
		}
		if errors.As(err, &withResult) {
			return securityFrame(id, false, code, err.Error(), withResult.Result()), true
		}
		return securityFrame(id, false, code, err.Error(), nil), true
	}
	return securityFrame(id, true, "", "", res), true
}

func decodeStrict(raw []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("请求包含多余 JSON 值")
		}
		return err
	}
	return nil
}

func securityFrame(id string, ok bool, code, msg string, data any) protocol.Frame {
	var raw json.RawMessage
	if data != nil {
		if encoded, err := json.Marshal(data); err == nil {
			raw = encoded
		} else {
			ok, code, msg, raw = false, "internal", err.Error(), nil
		}
	}
	return protocol.Frame{Type: protocol.TypeToolResult, ID: id, ToolResult: &protocol.ToolResult{
		OK: ok, Code: code, Msg: msg, Data: raw,
	}}
}
