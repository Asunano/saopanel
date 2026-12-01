package automation

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Surveyor collects the read-only facts. The module supplies the registry
// snapshot; the database queries stay here so they are testable without a
// running HTTP server.
type Surveyor interface {
	Survey(ctx context.Context) (Report, error)
}

// DBSurveyor is the production surveyor.
type DBSurveyor struct {
	DB      *sql.DB
	Modules func() []ModuleStatus
	Now     func() time.Time
}

// Survey builds one report. Missing optional tables are reported as zero
// counts, never as a failed inspection: an older database must still produce
// a useful first report after upgrade.
func (s DBSurveyor) Survey(ctx context.Context) (Report, error) {
	if s.DB == nil {
		return Report{}, fmt.Errorf("ai automation: database is not wired")
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	at := now().UTC()
	out := Report{GeneratedAt: at, Modules: s.modules()}
	out.Nodes = NodeSummary{Online: s.count(ctx,
		`SELECT COUNT(DISTINCT node_id) FROM sp_metrics_samples WHERE ts>=?`,
		at.Unix()-120), Source: "monitor samples in the last 120s"}
	out.Sites = s.count(ctx, `SELECT COUNT(*) FROM sp_sites`)
	out.Databases = s.count(ctx, `SELECT COUNT(*) FROM sp_databases`)
	out.Backups = s.backups(ctx, at)
	out.Security = s.security(ctx, at)
	out.Health, out.Findings = verdict(out)
	return out, nil
}

func (s DBSurveyor) modules() []ModuleStatus {
	if s.Modules == nil {
		return []ModuleStatus{}
	}
	return s.Modules()
}

func (s DBSurveyor) backups(ctx context.Context, at time.Time) BackupSummary {
	var out BackupSummary
	out.Last24h = s.count(ctx,
		`SELECT COUNT(*) FROM sp_site_backups WHERE created_at>=?`,
		at.Add(-24*time.Hour).UnixMilli())
	out.Failed = s.count(ctx,
		`SELECT COUNT(*) FROM sp_site_backups WHERE created_at>=? AND state='failed'`,
		at.Add(-24*time.Hour).UnixMilli())
	_ = s.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(created_at),0) FROM sp_site_backups`).
		Scan(&out.Latest)
	return out
}

func (s DBSurveyor) security(ctx context.Context, at time.Time) SecuritySummary {
	var out SecuritySummary
	var enabled int
	_ = s.DB.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM auth_totp t
		 JOIN users u ON u.id = t.user_id
		 WHERE t.enabled = 1 AND u.role = 'admin'`).Scan(&enabled)
	out.TwoFactorEnabled = enabled > 0
	out.LoginFailures24h = s.count(ctx, `SELECT COUNT(*) FROM audit_logs
		WHERE ts>=? AND (event LIKE '%login_failed%' OR event LIKE '%auth.login.fail%')`,
		at.Add(-24*time.Hour).UTC().Format("2006-01-02T15:04:05.000000000Z07:00"))
	out.ActiveAlerts = s.count(ctx,
		`SELECT COUNT(*) FROM sp_alert_events WHERE status IN ('firing','acknowledged')`)
	return out
}

func (s DBSurveyor) count(ctx context.Context, query string, args ...any) int {
	var n int
	if err := s.DB.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
		return 0
	}
	return n
}

func verdict(r Report) (string, []string) {
	findings := make([]string, 0, 8)
	unhealthy := 0
	for _, m := range r.Modules {
		if m.Enabled && m.Health != "ok" && m.Health != "" {
			unhealthy++
			findings = append(findings, fmt.Sprintf("模块 %s 健康状态为 %s", m.Title, m.Health))
		}
	}
	if !r.Security.TwoFactorEnabled {
		findings = append(findings, "管理员尚未启用两步验证")
	}
	if r.Backups.Failed > 0 {
		findings = append(findings, fmt.Sprintf("最近 24 小时有 %d 个站点备份失败", r.Backups.Failed))
	}
	if r.Security.ActiveAlerts > 0 {
		findings = append(findings, fmt.Sprintf("当前有 %d 条活动告警", r.Security.ActiveAlerts))
	}
	if r.Security.LoginFailures24h > 0 {
		findings = append(findings, fmt.Sprintf("最近 24 小时有 %d 次登录失败", r.Security.LoginFailures24h))
	}
	if unhealthy > 0 || r.Backups.Failed > 0 {
		return "risk", findings
	}
	if len(findings) > 0 {
		return "attention", findings
	}
	return "ok", findings
}

// Text is the compact body stored in the docs step and sent to webhooks.
func (r Report) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "健康：%s\n节点在线：%d\n站点：%d · 数据库：%d\n",
		r.Health, r.Nodes.Online, r.Sites, r.Databases)
	fmt.Fprintf(&b, "备份：24h %d 次，失败 %d 次\n两步验证：%s · 登录失败：%d · 活动告警：%d\n",
		r.Backups.Last24h, r.Backups.Failed, yesNo(r.Security.TwoFactorEnabled),
		r.Security.LoginFailures24h, r.Security.ActiveAlerts)
	if len(r.Findings) == 0 {
		b.WriteString("发现：无\n")
		return b.String()
	}
	b.WriteString("发现：\n")
	for _, f := range r.Findings {
		b.WriteString("- " + f + "\n")
	}
	return b.String()
}

func yesNo(v bool) string {
	if v {
		return "已启用"
	}
	return "未启用"
}
