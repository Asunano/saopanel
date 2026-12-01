package sshdharden

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	managedBegin = "# BEGIN SAOPANEL SSH HARDENING"
	managedEnd   = "# END SAOPANEL SSH HARDENING"
)

type target struct {
	sshd      string
	systemctl string
	unit      string
	main      string
	managed   string
}

func (m *Manager) resolveTarget() (target, error) {
	if m.opts.StateDir == "" || m.opts.BackupRoot == "" {
		return target{}, coded("ssh_hardening_unavailable", "agent 没有配置 SSH 加固状态目录")
	}
	main := filepath.Join(m.opts.Root, sshdMainConfig)
	if _, err := os.Stat(main); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return target{}, coded("ssh_config_missing", "SSH 主配置不存在："+main)
		}
		return target{}, coded("ssh_hardening_unavailable", "无法读取 SSH 配置："+err.Error())
	}
	sshd, err := m.binary(m.opts.Sshd)
	if err != nil {
		return target{}, coded("ssh_sshd_missing", "找不到 sshd："+err.Error())
	}
	systemctl, err := m.binary(m.opts.Systemctl)
	if err != nil {
		return target{}, coded("ssh_systemd_missing", "找不到 systemctl："+err.Error())
	}
	unit := m.opts.Unit
	if unit == "" {
		unit = detectUnit()
		if unit == "" {
			return target{}, coded("ssh_unit_missing", "未找到 ssh.service 或 sshd.service")
		}
		if _, err := os.Stat("/run/systemd/system"); err != nil {
			return target{}, coded("ssh_systemd_missing", "systemd 未运行，无法安全 reload SSH")
		}
	}
	return target{
		sshd:      sshd,
		systemctl: systemctl,
		unit:      unit,
		main:      main,
		managed:   filepath.Join(m.opts.Root, "saopanel", "99-hardening.conf"),
	}, nil
}

func (m *Manager) binary(name string) (string, error) {
	if strings.ContainsAny(name, `/\`) {
		if info, err := os.Stat(name); err != nil || info.IsDir() {
			return "", fmt.Errorf("%s 不可执行", name)
		}
		return name, nil
	}
	if m.opts.LookPath == nil {
		return "", fmt.Errorf("没有配置 PATH 解析器")
	}
	return m.opts.LookPath(name)
}

func detectUnit() string {
	dirs := []string{"/etc/systemd/system", "/lib/systemd/system", "/usr/lib/systemd/system"}
	for _, unit := range []string{"ssh.service", "sshd.service"} {
		for _, dir := range dirs {
			if _, err := os.Stat(filepath.Join(dir, unit)); err == nil {
				return unit
			}
		}
	}
	return ""
}

func renderMain(original []byte, managed string) ([]byte, error) {
	text, err := stripManagedBlock(string(original), managed)
	if err != nil {
		return nil, err
	}
	text = commentPortLines(text)
	block := managedBegin + "\nInclude " + managed + "\n" + managedEnd + "\n"
	return []byte(block + text), nil
}

func stripManagedBlock(text, managed string) (string, error) {
	begin := strings.Index(text, managedBegin)
	end := strings.Index(text, managedEnd)
	switch {
	case begin >= 0 && end < begin:
		return "", coded("ssh_config_invalid", "SSH 主配置中的 SAO Panel 标记块损坏")
	case begin >= 0:
		tail := text[end+len(managedEnd):]
		tail = strings.TrimPrefix(tail, "\r\n")
		tail = strings.TrimPrefix(tail, "\n")
		text = text[:begin] + tail
	case end >= 0:
		return "", coded("ssh_config_invalid", "SSH 主配置中的 SAO Panel 标记块缺少开始标记")
	}
	var kept []string
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "Include "+managed {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n"), nil
}

func commentPortLines(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if activeDirective(line, "port") {
			lines[i] = "# saopanel-disabled-port: " + line
		}
	}
	return strings.Join(lines, "\n")
}

func activeDirective(line, want string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return false
	}
	fields := strings.Fields(trimmed)
	return len(fields) > 0 && strings.EqualFold(fields[0], want)
}

func renderManaged(ports []int, req protocolRequest, prior []byte) []byte {
	old := managedDirectives(prior)
	var b strings.Builder
	b.WriteString("# Managed by SAO Panel. Manual edits are overwritten by the next apply.\n")
	for _, port := range ports {
		fmt.Fprintf(&b, "Port %d\n", port)
	}
	if req.DisableRoot {
		b.WriteString("PermitRootLogin no\n")
	} else if value := old["permitrootlogin"]; value != "" {
		b.WriteString("PermitRootLogin " + value + "\n")
	}
	if req.DisablePassword {
		b.WriteString("PasswordAuthentication no\n")
		b.WriteString("KbdInteractiveAuthentication no\n")
	} else {
		if value := old["passwordauthentication"]; value != "" {
			b.WriteString("PasswordAuthentication " + value + "\n")
		}
		if value := old["kbdinteractiveauthentication"]; value != "" {
			b.WriteString("KbdInteractiveAuthentication " + value + "\n")
		}
	}
	if req.DisableRoot || req.DisablePassword {
		b.WriteString("PubkeyAuthentication yes\n")
	} else if value := old["pubkeyauthentication"]; value != "" {
		b.WriteString("PubkeyAuthentication " + value + "\n")
	}
	return []byte(b.String())
}

func managedDirectives(raw []byte) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(stripComment(line))
		if len(fields) < 2 || strings.EqualFold(fields[0], "port") {
			continue
		}
		key := strings.ToLower(fields[0])
		out[key] = valueOf(fields[1:])
	}
	return out
}

// protocolRequest avoids importing pkg/protocol in every render signature while
// keeping the renderer independent of transport details.
type protocolRequest struct {
	DisableRoot     bool
	DisablePassword bool
}
