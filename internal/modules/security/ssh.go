package security

// SSH is audited as a configuration, not as a service: the effective values
// are resolved through Include directives with the same first-obtained-value
// rule sshd uses. The audit never writes sshd_config.

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
)

const sshDefaultConfig = "sshd_config"

// SSHAudit reads the daemon's effective global settings and grades them.
func (m *Module) SSHAudit(context.Context) SSHAudit {
	return auditSSH(m.config())
}

func auditSSH(d Deps) SSHAudit {
	configPath := filepath.Join(d.SSHConfigDir, sshDefaultConfig)
	out := SSHAudit{
		ConfigPath: configPath,
		Files:      []string{},
		Checks:     []SSHCheck{},
		Overall:    OverallUnknown,
	}
	cfg, err := parseSSHConfig(d.SSHConfigDir)
	if err != nil {
		out.Reason = "无法读取 SSH 配置：" + err.Error()
		return out
	}
	settings := effectiveSSH(cfg)
	checks, overall := gradeSSH(settings, cfg)
	out.Available = true
	out.Files = cfg.files
	out.Settings = settings
	out.Checks = checks
	out.Overall = overall
	return out
}

func effectiveSSH(cfg sshConfig) SSHSettings {
	settings := SSHSettings{
		Ports:                  []int{},
		AllowUsers:             []string{},
		Includes:               append([]string(nil), cfg.includes...),
		MatchBlocks:            cfg.matchBlocks,
		PermitRootLogin:        valueOr(cfg, "permitrootlogin", "prohibit-password"),
		PasswordAuthentication: valueOr(cfg, "passwordauthentication", "yes"),
		PubkeyAuthentication:   valueOr(cfg, "pubkeyauthentication", "yes"),
	}
	for _, entry := range cfg.entries {
		if entry.key == "port" {
			if port, ok := parsePort(entry.value); ok && !containsPort(settings.Ports, port) {
				settings.Ports = append(settings.Ports, port)
			}
		}
		if entry.key == "allowusers" {
			settings.AllowUsers = appendUnique(settings.AllowUsers, strings.Fields(entry.value)...)
		}
	}
	if len(settings.Ports) == 0 {
		settings.Ports = []int{22}
	}
	if settings.AllowUsers == nil {
		settings.AllowUsers = []string{}
	}
	if settings.Includes == nil {
		settings.Includes = []string{}
	}
	return settings
}

func valueOr(cfg sshConfig, key, fallback string) string {
	if v := firstValue(cfg, key); v != "" {
		return strings.ToLower(strings.TrimSpace(v))
	}
	return fallback
}

func firstValue(cfg sshConfig, key string) string {
	for _, entry := range cfg.entries {
		if entry.key == key {
			return entry.value
		}
	}
	return ""
}

func parsePort(value string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || n < 1 || n > 65535 {
		return 0, false
	}
	return n, true
}

func containsPort(ports []int, port int) bool {
	for _, p := range ports {
		if p == port {
			return true
		}
	}
	return false
}

func appendUnique(dst []string, values ...string) []string {
	for _, v := range values {
		if v == "" || containsString(dst, v) {
			continue
		}
		dst = append(dst, v)
	}
	return dst
}

func containsString(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

func gradeSSH(settings SSHSettings, cfg sshConfig) ([]SSHCheck, string) {
	checks := []SSHCheck{
		gradePort(settings, cfg),
		gradeRoot(settings, cfg),
		gradePassword(settings, cfg),
		gradePubkey(settings, cfg),
		gradeAllowUsers(settings, cfg),
	}
	overall := OverallOK
	for _, check := range checks {
		overall = raise(overall, check.Severity)
	}
	return checks, overall
}

func sourceFor(cfg sshConfig, key string) string {
	for _, entry := range cfg.entries {
		if entry.key == key {
			return entry.source
		}
	}
	return "OpenSSH 默认值"
}

func gradePort(settings SSHSettings, cfg sshConfig) SSHCheck {
	value := joinPorts(settings.Ports)
	check := SSHCheck{
		Key: "Port", Value: value, Source: sourceFor(cfg, "port"),
		Expected: "非默认端口可减少扫描噪音（不是安全边界）",
		Status:   "pass", Severity: SeverityInfo,
		Message: "SSH 监听端口已读取。",
	}
	if containsPort(settings.Ports, 22) {
		check.Status = "info"
		check.Message = "使用默认端口 22；这会承受更多自动化扫描，但改端口不能替代认证加固。"
	}
	return check
}

func gradeRoot(settings SSHSettings, cfg sshConfig) SSHCheck {
	check := SSHCheck{
		Key: "PermitRootLogin", Value: settings.PermitRootLogin,
		Source:   sourceFor(cfg, "permitrootlogin"),
		Expected: "no",
	}
	switch settings.PermitRootLogin {
	case "no":
		check.Status, check.Severity = "pass", SeverityInfo
		check.Message = "root 不能通过 SSH 登录。"
	case "yes":
		check.Status, check.Severity = "fail", SeverityHigh
		check.Message = "root 可以用密码或公钥直接登录；一旦密码泄露，攻击者直接获得最高权限。"
	case "prohibit-password", "without-password":
		check.Status, check.Severity = "warning", SeverityMedium
		check.Message = "root 禁止密码登录，但仍允许公钥登录；建议改为 no 并要求普通用户提权。"
	case "forced-commands-only":
		check.Status, check.Severity = "pass", SeverityLow
		check.Message = "root 只允许强制命令登录；影响面较小，但仍不如 no。"
	default:
		check.Status, check.Severity = "warning", SeverityMedium
		check.Message = "无法识别的 PermitRootLogin 值，按保守口径处理。"
	}
	return check
}

func gradePassword(settings SSHSettings, cfg sshConfig) SSHCheck {
	check := SSHCheck{
		Key: "PasswordAuthentication", Value: settings.PasswordAuthentication,
		Source: sourceFor(cfg, "passwordauthentication"), Expected: "no",
	}
	if settings.PasswordAuthentication == "no" {
		check.Status, check.Severity = "pass", SeverityInfo
		check.Message = "SSH 不接受密码认证。"
		return check
	}
	check.Status, check.Severity = "fail", SeverityHigh
	check.Message = "SSH 接受密码认证；公网主机应关闭密码并只允许公钥或硬件密钥。"
	if settings.PermitRootLogin != "yes" {
		check.Severity = SeverityMedium
	}
	return check
}

func gradePubkey(settings SSHSettings, cfg sshConfig) SSHCheck {
	check := SSHCheck{
		Key: "PubkeyAuthentication", Value: settings.PubkeyAuthentication,
		Source: sourceFor(cfg, "pubkeyauthentication"), Expected: "yes",
	}
	if settings.PubkeyAuthentication == "no" {
		check.Status, check.Severity = "fail", SeverityHigh
		check.Message = "公钥认证被关闭；这会迫使主机退回较弱或不可审计的登录方式。"
		return check
	}
	check.Status, check.Severity = "pass", SeverityInfo
	check.Message = "公钥认证可用。"
	return check
}

func gradeAllowUsers(settings SSHSettings, cfg sshConfig) SSHCheck {
	check := SSHCheck{
		Key: "AllowUsers", Expected: "至少限制一个运维账号",
		Source: sourceFor(cfg, "allowusers"),
	}
	if len(settings.AllowUsers) == 0 {
		check.Value = "（未设置）"
		check.Status, check.Severity = "warning", SeverityLow
		check.Message = "未限制可登录用户；任何系统账号都可能成为爆破目标。"
		return check
	}
	check.Value = strings.Join(settings.AllowUsers, " ")
	check.Status, check.Severity = "pass", SeverityInfo
	check.Message = "已限制可登录用户列表。"
	return check
}

func joinPorts(ports []int) string {
	parts := make([]string, 0, len(ports))
	for _, port := range ports {
		parts = append(parts, strconv.Itoa(port))
	}
	return strings.Join(parts, ", ")
}

func raise(current, severity string) string {
	switch severity {
	case SeverityHigh:
		return OverallRisk
	case SeverityMedium, SeverityLow:
		if current == OverallRisk {
			return current
		}
		return OverallAttention
	}
	return current
}
