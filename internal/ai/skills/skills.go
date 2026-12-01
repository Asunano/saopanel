// Package skills turns the five assistant scenarios into configuration.
//
// A skill is not code: it contributes a prompt fragment, a tool whitelist, a
// checklist and an output template. The loop asks this package which tools are
// visible, so disabling "deploy" removes only the tools no enabled scenario
// offers. Tools mentioned by no scenario stay available as general operations.
package skills

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	aitools "saopanel/internal/ai/tools"
)

// Skill is one scenario definition plus its operator switch.
type Skill struct {
	ID             string   `json:"id"`
	Title          string   `json:"title"`
	Description    string   `json:"description"`
	Enabled        bool     `json:"enabled"`
	SystemPrompt   string   `json:"system_prompt"`
	Tools          []string `json:"tools"`
	Checklist      []string `json:"checklist"`
	OutputTemplate string   `json:"output_template"`
}

// Execer is the panel's single-write queue.
type Execer interface {
	Exec(ctx context.Context, query string, args ...any) error
}

// Store merges the code-defined definitions with sp_ai_skills.
type Store struct {
	db  *sql.DB
	w   Execer
	now func() time.Time
}

// New builds the store. A nil db returns built-in defaults only; this is what
// keeps module-list and tests independent from a database.
func New(db *sql.DB, w Execer, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, w: w, now: now}
}

// Update is one PUT row.
type Update struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

// List returns all five skills in stable order with stored switches applied.
func (s *Store) List(ctx context.Context) ([]Skill, error) {
	out := Definitions()
	if s.db == nil {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,enabled FROM sp_ai_skills`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	stored := map[string]bool{}
	for rows.Next() {
		var id string
		var enabled int
		if err := rows.Scan(&id, &enabled); err != nil {
			return nil, err
		}
		stored[id] = enabled != 0
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if enabled, ok := stored[out[i].ID]; ok {
			out[i].Enabled = enabled
		}
	}
	return out, nil
}

// Set applies enabled switches. It validates every id before writing any row,
// so a typo cannot leave half a configuration committed.
func (s *Store) Set(ctx context.Context, updates []Update) ([]Skill, error) {
	if s.w == nil {
		return nil, errors.New("ai skills: write store unavailable")
	}
	defined := map[string]bool{}
	for _, d := range Definitions() {
		defined[d.ID] = true
	}
	if len(updates) == 0 {
		return nil, errors.New("ai skills: at least one skill is required")
	}
	now := s.now().UTC().UnixMilli()
	for _, u := range updates {
		if !defined[strings.TrimSpace(u.ID)] {
			return nil, fmt.Errorf("ai skills: unknown skill %q", u.ID)
		}
	}
	for _, u := range updates {
		enabled := 0
		if u.Enabled {
			enabled = 1
		}
		if err := s.w.Exec(ctx, `INSERT INTO sp_ai_skills (id,enabled,updated_at)
			VALUES (?,?,?) ON CONFLICT(id) DO UPDATE SET
			enabled=excluded.enabled, updated_at=excluded.updated_at`,
			strings.TrimSpace(u.ID), enabled, now); err != nil {
			return nil, err
		}
	}
	return s.List(ctx)
}

// EnabledMap is what the tool filter needs. An error means the caller should
// fail open: a database hiccup must not silently remove capabilities.
func (s *Store) EnabledMap(ctx context.Context) (map[string]bool, error) {
	list, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(list))
	for _, skill := range list {
		out[skill.ID] = skill.Enabled
	}
	return out, nil
}

// Filter hides tools that belong exclusively to disabled scenarios.
//
// "Belongs" is a glob match against a scenario's whitelist. A tool covered by
// an enabled scenario, or by no scenario at all, remains visible. Memory tools
// are always available because they are the recovery path when a long task is
// interrupted.
func Filter(list []aitools.Tool, enabled map[string]bool) []aitools.Tool {
	if enabled == nil {
		return list
	}
	defs := Definitions()
	owned := func(name string) (all []string, active bool) {
		for _, d := range defs {
			if !matchesAny(name, d.Tools) {
				continue
			}
			all = append(all, d.ID)
			if enabled[d.ID] {
				active = true
			}
		}
		return all, active
	}
	out := make([]aitools.Tool, 0, len(list))
	for _, t := range list {
		if alwaysVisible(t.Name) {
			out = append(out, t)
			continue
		}
		all, active := owned(t.Name)
		if len(all) == 0 || active {
			out = append(out, t)
		}
	}
	return out
}

// PromptHints renders the enabled scenarios into the system prompt. The limit
// is intentional: a skill is a focused checklist, not a second manual.
func PromptHints(list []Skill) string {
	var b strings.Builder
	for _, s := range list {
		if !s.Enabled {
			continue
		}
		b.WriteString("\n[技能] " + s.Title + "：" + s.SystemPrompt + "\n")
		if len(s.Checklist) > 0 {
			b.WriteString("检查清单：" + strings.Join(s.Checklist, "；") + "\n")
		}
		if s.OutputTemplate != "" {
			b.WriteString("输出格式：" + s.OutputTemplate + "\n")
		}
	}
	return b.String()
}

// Definitions returns the shipped scenarios. The tool patterns intentionally
// follow real registry names; a pattern that matches nothing is harmless.
func Definitions() []Skill {
	return []Skill{diagnoseSkill(), securitySkill(), deploySkill(), perfSkill(), backupSkill()}
}

func diagnoseSkill() Skill {
	return Skill{
		ID: "diagnose", Title: "故障诊断", Enabled: true,
		Description:  "网站 502、访问慢、磁盘满，用证据定位根因。",
		SystemPrompt: "按“现象→证据→根因→建议”排查；先读日志和状态，不要先改配置。",
		Tools: []string{
			"logs.*", "site.get", "site.versions", "site.ssl.status",
			"system.info", "system.services", "system.processes",
			"monitor.history", "monitor.alerts.list",
		},
		Checklist: []string{
			"确认影响范围与开始时间", "检查服务、端口、证书与磁盘",
			"从日志找到第一条可复现错误", "给出最小修复建议并标注需审批项",
		},
		OutputTemplate: "结论（一句话）\n证据（命令/日志片段）\n根因\n建议修复（风险与回滚）",
	}
}

func securitySkill() Skill {
	return Skill{
		ID: "security", Title: "安全体检", Enabled: true,
		Description:  "检查 SSH、防火墙、端口、证书和登录风险。",
		SystemPrompt: "只读检查优先；发现风险按高/中/低分级，写操作只给预演，不直接执行。",
		Tools:        []string{"sec.*", "site.ssl.status", "logs.query"},
		Checklist: []string{
			"SSH 是否允许密码登录/root", "防火墙是否启用且规则最小化",
			"公网端口是否必要", "证书是否临期", "登录失败与 2FA 状态",
		},
		OutputTemplate: "风险分级\n高风险（影响/证据/修复）\n中风险\n低风险\n建议执行顺序",
	}
}

func deploySkill() Skill {
	return Skill{
		ID: "deploy", Title: "部署上线", Description: "把新项目或新版本部署到站点。",
		SystemPrompt: "先列出将改动的文件、站点和服务，逐步执行；每一步都要能在失败时回滚。",
		Tools: []string{
			"file.*", "appstore.*", "site.create", "site.update",
			"site.apply", "cron.*", "system.services",
		},
		Checklist: []string{
			"确认运行时与依赖", "备份现有站点/配置", "写入文件并校验",
			"重载服务", "访问验证并保留日志证据",
		},
		OutputTemplate: "部署计划\n执行结果（逐步）\n访问验证\n失败时的回滚点",
	}
}

func perfSkill() Skill {
	return Skill{
		ID: "perf", Title: "性能优化", Description: "定位慢请求、资源瓶颈和慢查询。",
		SystemPrompt: "先测量再优化；区分 CPU、内存、磁盘、网络和应用层瓶颈。",
		Tools: []string{
			"monitor.*", "logs.query", "logs.errors", "logs.summary", "site.get",
		},
		Checklist: []string{
			"基线指标与时间窗", "最慢请求/错误 Top N", "资源瓶颈与配置",
			"逐项优化并复测",
		},
		OutputTemplate: "瓶颈结论\n证据与指标\n优化项（收益/风险/审批）\n复测结果",
	}
}

func backupSkill() Skill {
	return Skill{
		ID: "backup", Title: "备份恢复", Description: "创建、验证和恢复站点/数据库备份。",
		SystemPrompt: "先确认恢复点和保留策略；恢复前再做一次安全备份，任何覆盖写都要审批。",
		Tools: []string{
			"appstore.*", "cron.*", "site.versions", "site.restore",
			"file.*", "database.server_backup", "database.server_restore",
		},
		Checklist: []string{
			"确认对象、频率与保留份数", "创建一次并校验归档",
			"演练恢复或列出回滚步骤", "记录最近成功/失败时间",
		},
		OutputTemplate: "备份策略\n本次执行结果\n校验证据\n恢复步骤与风险",
	}
}

func alwaysVisible(name string) bool {
	return strings.HasPrefix(name, "docs.") || strings.HasPrefix(name, "plan.")
}

func matchesAny(name string, patterns []string) bool {
	for _, p := range patterns {
		if match(p, name) {
			return true
		}
	}
	return false
}

// match supports the only wildcard the shipped scenarios need: a trailing *.
func match(pattern, name string) bool {
	if pattern == name {
		return true
	}
	if strings.HasSuffix(pattern, "*") {
		return strings.HasPrefix(name, strings.TrimSuffix(pattern, "*"))
	}
	return false
}

// IDs is a small test/help surface.
func IDs(list []Skill) []string {
	out := make([]string, 0, len(list))
	for _, s := range list {
		out = append(out, s.ID)
	}
	sort.Strings(out)
	return out
}
