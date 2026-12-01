package security

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"saopanel/internal/core/audit"
	"saopanel/pkg/protocol"
)

var sshUserRE = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// SSHHardenInput is the browser request. Confirm is the hostname the operator
// read back from the dry-run; it is never sent to the agent.
type SSHHardenInput struct {
	Confirm         string `json:"confirm"`
	Port            int    `json:"port"`
	DisableRoot     bool   `json:"disable_root"`
	DisablePassword bool   `json:"disable_password"`
	AdminUser       string `json:"admin_user"`
}

func (in SSHHardenInput) request(dryRun bool) protocol.SSHHardenRequest {
	return protocol.SSHHardenRequest{
		DryRun: dryRun, Port: in.Port,
		DisableRoot: in.DisableRoot, DisablePassword: in.DisablePassword,
		AdminUser: strings.TrimSpace(in.AdminUser),
	}
}

func validateHardenInput(in SSHHardenInput) error {
	if in.Port < 1 || in.Port > 65535 {
		return coded(protocol.CodeSSHPortInvalid, "SSH 端口必须在 1..65535")
	}
	if !in.DisableRoot && !in.DisablePassword {
		return nil
	}
	user := strings.TrimSpace(in.AdminUser)
	if user == "" || !sshUserRE.MatchString(user) {
		return coded(protocol.CodeSSHUserInvalid, "禁用 root 或密码登录前必须指定一个有公钥的管理用户")
	}
	if in.DisableRoot && user == "root" {
		return coded(protocol.CodeSSHUserInvalid, "禁用 root 登录时管理用户不能是 root")
	}
	return nil
}

// HardenSSH runs the dry-run/apply flow. An apply first asks the agent for a
// plan, verifies typed confirmation against that hostname, and only then asks
// the agent to write. The agent repeats every precondition before writing.
func (m *Module) HardenSSH(ctx context.Context, in SSHHardenInput, dryRun bool, actor string) (protocol.SSHHardenResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := validateHardenInput(in); err != nil {
		emitSSHAudit(ctx, dryRun, actor, in, protocol.SSHHardenResult{}, err)
		return protocol.SSHHardenResult{}, err
	}
	if !dryRun {
		plan, err := m.callSSH(ctx, in.request(true))
		if err != nil {
			emitSSHAudit(ctx, dryRun, actor, in, protocol.SSHHardenResult{}, err)
			return protocol.SSHHardenResult{}, err
		}
		if err := checkConfirm(in.Confirm, plan); err != nil {
			emitSSHAudit(ctx, dryRun, actor, in, plan, err)
			return protocol.SSHHardenResult{}, err
		}
		result, err := m.callSSH(ctx, in.request(false))
		emitSSHAudit(ctx, false, actor, in, result, err)
		return result, err
	}
	result, err := m.callSSH(ctx, in.request(true))
	emitSSHAudit(ctx, true, actor, in, result, err)
	return result, err
}

func checkConfirm(confirm string, plan protocol.SSHHardenResult) error {
	want := strings.TrimSpace(confirm)
	if want == "" {
		return coded(CodeConfirmInvalid, "应用 SSH 加固需要输入主机名确认")
	}
	if plan.Hostname == "" || !strings.EqualFold(want, plan.Hostname) {
		return coded(CodeConfirmInvalid, "确认主机名与 agent 报告的主机名不一致")
	}
	return nil
}

func emitSSHAudit(ctx context.Context, dryRun bool, actor string, in SSHHardenInput, res protocol.SSHHardenResult, err error) {
	event := "security.ssh.harden.apply"
	if dryRun {
		event = "security.ssh.harden.preview"
	}
	outcome := "planned"
	if !dryRun {
		outcome = "applied"
	}
	if err != nil {
		outcome = "failed"
	}
	extra := map[string]any{
		"outcome":                 outcome,
		"port":                    in.Port,
		"ssh_user":                strings.TrimSpace(in.AdminUser),
		"root_login_disabled":     in.DisableRoot,
		"password_login_disabled": in.DisablePassword,
	}
	if res.Hostname != "" {
		extra["hostname"] = res.Hostname
	}
	if len(res.TargetPorts) > 0 {
		extra["target_ports"] = res.TargetPorts
	}
	if len(res.EscapePorts) > 0 {
		extra["escape_ports"] = res.EscapePorts
	}
	if res.BackupDir != "" {
		extra["backup_name"] = filepath.Base(res.BackupDir)
	}
	if names := backupNames(res); len(names) > 0 {
		extra["backup_names"] = names
	}
	if err != nil {
		if code := errorCode(err); code != "" {
			extra["error_code"] = code
		}
	}
	audit.Emit(ctx, audit.Event{
		Actor:  actor,
		Event:  event,
		Module: Name,
		Tool:   sshHardenTool,
		Extra:  extra,
	})
}

func backupNames(res protocol.SSHHardenResult) []string {
	var out []string
	for _, path := range res.BackupFiles {
		if name := filepath.Base(path); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func errorCode(err error) string {
	var coded interface{ Code() string }
	if errors.As(err, &coded) {
		return coded.Code()
	}
	return ""
}
