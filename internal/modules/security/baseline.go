package security

// The baseline is an aggregation, not a new source of truth. Every section is
// collected independently so one missing file or one denied /proc read degrades
// that section only; the page still renders the rest with an explicit reason.

import (
	"context"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Baseline assembles the read-only security picture.
func (m *Module) Baseline(ctx context.Context) Baseline {
	d := m.config()
	now := d.Now()
	out := Baseline{
		GeneratedAt:  now.UTC().Format(time.RFC3339),
		Panel:        panelStatus(d.PanelListen),
		SSH:          auditSSH(d),
		Ports:        collectPorts(d),
		Firewall:     detectFirewall(d),
		Certificates: m.certificates(ctx, now),
		Disk:         diskUsage(d.DataDir),
		TwoFactor:    m.twoFactor(ctx),
	}
	out.Findings = baselineFindings(out)
	out.Overall = baselineOverall(out)
	return out
}

func panelStatus(listen string) PanelStatus {
	out := PanelStatus{Listen: listen, Exposure: "unknown"}
	host, portText, err := net.SplitHostPort(strings.TrimSpace(listen))
	if err != nil {
		return out
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return out
	}
	out.Port = port
	out.Address = host
	switch {
	case host == "" || host == "0.0.0.0" || host == "::":
		out.Exposure = "public"
	case host == "127.0.0.1" || host == "::1" || strings.EqualFold(host, "localhost"):
		out.Exposure = "loopback"
	default:
		out.Exposure = "specific"
	}
	return out
}

func baselineFindings(b Baseline) []Finding {
	out := []Finding{}
	out = append(out, sshFindings(b.SSH)...)
	out = append(out, panelFinding(b.Panel, b.Ports)...)
	out = append(out, firewallFinding(b.Firewall)...)
	out = append(out, certificateFindings(b.Certificates)...)
	out = append(out, diskFinding(b.Disk)...)
	out = append(out, twoFactorFinding(b.TwoFactor)...)
	sort.SliceStable(out, func(i, j int) bool {
		return severityRank(out[i].Severity) > severityRank(out[j].Severity)
	})
	return out
}

func sshFindings(audit SSHAudit) []Finding {
	if !audit.Available {
		return []Finding{{
			Code: "ssh.unavailable", Title: "SSH 配置不可用",
			Detail: audit.Reason, Severity: SeverityInfo, Source: "ssh",
		}}
	}
	out := []Finding{}
	for _, check := range audit.Checks {
		if check.Status != "fail" && check.Status != "warning" {
			continue
		}
		out = append(out, Finding{
			Code: "ssh." + strings.ToLower(check.Key), Title: "SSH " + check.Key,
			Detail: check.Message, Severity: check.Severity, Source: check.Source,
		})
	}
	return out
}

func panelFinding(panel PanelStatus, ports PortsResult) []Finding {
	if panel.Port == 0 {
		return nil
	}
	binding := panel.Exposure
	if binding == "public" {
		return []Finding{{
			Code: "panel.public_bind", Title: "面板监听在所有网卡",
			Detail:   "面板监听地址是 " + panel.Listen + "；公网可达时请放在反向代理或防火墙之后。",
			Severity: SeverityHigh, Source: "panel",
		}}
	}
	if binding == "specific" && portListed(ports, panel.Port) {
		return []Finding{{
			Code: "panel.specific_bind", Title: "面板监听在指定地址",
			Detail:   "面板监听地址是 " + panel.Listen + "；确认该地址不是公网入口。",
			Severity: SeverityLow, Source: "panel",
		}}
	}
	return nil
}

func portListed(ports PortsResult, port int) bool {
	for _, l := range ports.Listeners {
		if l.Port == port {
			return true
		}
	}
	return false
}

func firewallFinding(status FirewallStatus) []Finding {
	switch status.Protection {
	case "active":
		return nil
	case "inactive":
		return []Finding{{
			Code: "firewall.inactive", Title: "未检测到启用的主机防火墙",
			Detail:   "ufw、firewalld、nftables、iptables 均未发现启用状态；公网主机应至少启用一层。",
			Severity: SeverityMedium, Source: "firewall",
		}}
	default:
		return []Finding{{
			Code: "firewall.unknown", Title: "防火墙运行态未知",
			Detail:   "检测到防火墙组件，但当前只读版本不执行外部命令，无法确认内核规则集是否生效。",
			Severity: SeverityLow, Source: "firewall",
		}}
	}
}

func certificateFindings(status CertificatesStatus) []Finding {
	if !status.Available {
		return []Finding{{
			Code: "tls.unavailable", Title: "证书状态不可用",
			Detail: status.Reason, Severity: SeverityInfo, Source: "certificates",
		}}
	}
	out := []Finding{}
	if status.Expired > 0 {
		out = append(out, Finding{
			Code: "tls.expired", Title: "证书已过期",
			Detail:   strconv.Itoa(status.Expired) + " 张证书已经过期，HTTPS 会失败或降级。",
			Severity: SeverityHigh, Source: "certificates",
		})
	}
	if status.Expiring > 0 {
		out = append(out, Finding{
			Code: "tls.expiring", Title: "证书即将到期",
			Detail:   strconv.Itoa(status.Expiring) + " 张证书将在 30 天内到期。",
			Severity: SeverityMedium, Source: "certificates",
		})
	}
	return out
}

func diskFinding(status DiskStatus) []Finding {
	if !status.Available || status.Severity == SeverityInfo {
		return nil
	}
	return []Finding{{
		Code: "disk.watermark", Title: "磁盘水位偏高",
		Detail:   status.Path + " 已使用 " + strconv.FormatFloat(status.UsedPct, 'f', 1, 64) + "%。",
		Severity: status.Severity, Source: "disk",
	}}
}

func twoFactorFinding(status TwoFactorStatus) []Finding {
	switch status.State {
	case "enabled":
		return nil
	case "not_enabled":
		return []Finding{{
			Code: "auth.2fa_not_enabled", Title: "两步验证尚未启用",
			Detail: status.Reason, Severity: SeverityInfo, Source: "auth",
		}}
	case "disabled":
		return []Finding{{
			Code: "auth.2fa_disabled", Title: "两步验证未启用",
			Detail: "登录表已有两步验证字段，但没有任何账号开启。", Severity: SeverityLow, Source: "auth",
		}}
	default:
		return []Finding{{
			Code: "auth.2fa_unknown", Title: "两步验证状态未知",
			Detail: status.Reason, Severity: SeverityInfo, Source: "auth",
		}}
	}
}

func baselineOverall(b Baseline) string {
	overall := OverallOK
	for _, finding := range b.Findings {
		switch finding.Severity {
		case SeverityHigh:
			return OverallRisk
		case SeverityMedium, SeverityLow:
			overall = OverallAttention
		}
	}
	if !b.SSH.Available && !b.Ports.Available && !b.Certificates.Available {
		return OverallUnknown
	}
	return overall
}

func severityRank(severity string) int {
	switch severity {
	case SeverityHigh:
		return 4
	case SeverityMedium:
		return 3
	case SeverityLow:
		return 2
	case SeverityInfo:
		return 1
	default:
		return 0
	}
}
