package firewallrules

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	ufwVersionRE = regexp.MustCompile(`(?m)^ufw\s+(\d+)\.(\d+)`)
	ufwLineRE    = regexp.MustCompile(`^\s*\[\s*(\d+)\]\s+(.*\S)\s*$`)
)

// ensureUFW checks the binary and the >=0.35 comment support. It returns
// active=false when ufw is installed but not enabled: a rule still writes, but
// the answer must warn that it is not in effect.
func (m *Manager) ensureUFW(ctx context.Context) (bool, error) {
	if _, err := m.opts.Host.LookPath("ufw"); err != nil {
		return false, coded(CodeUnsupported, "主机没有安装 ufw")
	}
	res, err := m.run(ctx, "ufw", "--version")
	if err != nil {
		return false, coded(CodeUnavailable, "执行 ufw --version 失败："+err.Error())
	}
	match := ufwVersionRE.FindStringSubmatch(res.Stdout)
	if res.ExitCode != 0 || len(match) < 3 {
		return false, coded(CodeUnsupported,
			"无法确认 ufw 版本；需要 ufw >= 0.35 才能在 status numbered 中显示规则注释")
	}
	major, _ := strconv.Atoi(match[1])
	minor, _ := strconv.Atoi(match[2])
	if major == 0 && minor < 35 {
		return false, codedf(CodeUnsupported,
			"ufw %d.%d 过旧；需要 >= 0.35 才能按 saopanel 注释安全管理规则", major, minor)
	}
	status, err := m.run(ctx, "ufw", "status")
	if err != nil {
		return false, coded(CodeUnavailable, "执行 ufw status 失败："+err.Error())
	}
	return strings.Contains(strings.ToLower(status.Stdout), "status: active"), nil
}

// ufwNumbers returns every rule number whose comment carries marker. A
// saopanel-looking comment that cannot be parsed is a warning and is never
// deleted (fail closed).
func (m *Manager) ufwNumbers(ctx context.Context, marker string) ([]int, []string, error) {
	res, err := m.run(ctx, "ufw", "status", "numbered")
	if err != nil {
		return nil, nil, coded(CodeInspectFailed, "执行 ufw status numbered 失败："+err.Error())
	}
	if res.ExitCode != 0 {
		return nil, nil, coded(CodeInspectFailed,
			"ufw status numbered 返回非零状态："+commandDetail(res))
	}
	lines := strings.Split(res.Stdout, "\n")
	numbers := make([]int, 0, 4)
	var warnings []string
	for _, line := range lines {
		match := ufwLineRE.FindStringSubmatch(line)
		if len(match) < 3 {
			continue
		}
		number, err := strconv.Atoi(match[1])
		if err != nil {
			continue
		}
		// The rule body before "#" can never contain a hash; the comment may.
		// Taking the first hash keeps marker parsing stable even when a note
		// contains " # ".
		idx := strings.Index(match[2], "#")
		if idx < 0 {
			continue
		}
		comment := strings.TrimSpace(match[2][idx+1:])
		if !strings.HasPrefix(comment, MarkerPrefix) {
			continue
		}
		found, ok := splitMarkerComment(comment)
		if !ok {
			warnings = append(warnings,
				"ufw 第 "+strconv.Itoa(number)+" 条注释无法解析，已跳过")
			continue
		}
		if found == marker {
			numbers = append(numbers, number)
		}
	}
	return numbers, warnings, nil
}

// addUFW writes every target and verifies the group. On a partial failure it
// deletes whatever marker already landed and reports the cleanup.
func (m *Manager) addUFW(ctx context.Context, e expansion, marker string) ([]string, error) {
	active, err := m.ensureUFW(ctx)
	if err != nil {
		return nil, err
	}
	if !active {
		// The old safe semantics only wrote ufw while it was active: an
		// inactive status has no numbered rules to verify or later delete.
		return nil, coded(CodeUnsupported,
			"ufw 已安装但未启用；本版本不会代为启用，请先在 P13-3 开关中启用")
	}
	var warnings []string
	comment := commentFor(marker, e.note)
	attempted := 0
	for _, target := range e.targets {
		attempted++
		res, runErr := m.run(ctx, ufwAddArgv(target, comment)...)
		if runErr != nil {
			m.cleanupUFW(ctx, marker)
			return warnings, coded(CodeApplyFailed, "执行 ufw 失败："+runErr.Error())
		}
		if res.ExitCode != 0 {
			m.cleanupUFW(ctx, marker)
			return warnings, coded(CodeApplyFailed, "ufw 添加规则失败："+commandDetail(res))
		}
	}
	numbers, parseWarnings, err := m.ufwNumbers(ctx, marker)
	warnings = append(warnings, parseWarnings...)
	if err != nil {
		m.cleanupUFW(ctx, marker)
		return warnings, err
	}
	if len(numbers) < attempted {
		m.cleanupUFW(ctx, marker)
		return warnings, codedf(CodeApplyFailed,
			"ufw 添加后只找到 %d/%d 条标记规则，已清理本次写入", len(numbers), attempted)
	}
	return warnings, nil
}

func (m *Manager) cleanupUFW(ctx context.Context, marker string) {
	// Cleanup must finish even when the request was canceled: a client timeout
	// must not leave a half-written group behind.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	numbers, _, err := m.ufwNumbers(ctx, marker)
	if err != nil {
		return
	}
	for i := len(numbers) - 1; i >= 0; i-- {
		_, _ = m.run(ctx, ufwDeleteArgv(numbers[i])...)
	}
}

// deleteUFW removes every rule carrying marker. Numbers are deleted from the
// tail so earlier numbers do not shift under the loop.
func (m *Manager) deleteUFW(ctx context.Context, marker string) (int, []string, error) {
	if _, err := m.opts.Host.LookPath("ufw"); err != nil {
		return 0, nil, nil
	}
	numbers, warnings, err := m.ufwNumbers(ctx, marker)
	if err != nil {
		return 0, warnings, err
	}
	for i := len(numbers) - 1; i >= 0; i-- {
		res, runErr := m.run(ctx, ufwDeleteArgv(numbers[i])...)
		if runErr != nil {
			return len(numbers) - 1 - i, warnings,
				coded(CodeApplyFailed, "执行 ufw 删除失败："+runErr.Error())
		}
		if res.ExitCode != 0 {
			return len(numbers) - 1 - i, warnings,
				coded(CodeApplyFailed, "ufw 删除规则失败："+commandDetail(res))
		}
	}
	left, parseWarnings, verifyErr := m.ufwNumbers(ctx, marker)
	warnings = append(warnings, parseWarnings...)
	if verifyErr != nil {
		return len(numbers), warnings, verifyErr
	}
	if len(left) > 0 {
		return len(numbers) - len(left), warnings, codedf(CodeApplyFailed,
			"ufw 删除后仍有 %d 条标记规则", len(left))
	}
	return len(numbers), warnings, nil
}

// commandDetail trims a command result into a bounded message.
func commandDetail(res ExecResult) string {
	text := strings.TrimSpace(res.Stderr)
	if text == "" {
		text = strings.TrimSpace(res.Stdout)
	}
	if len(text) > 300 {
		text = text[:300]
	}
	if text == "" {
		return "exit " + strconv.Itoa(res.ExitCode)
	}
	return text
}
