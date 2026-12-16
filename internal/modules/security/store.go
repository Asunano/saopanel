package security

// Database reads for the baseline, kept out of baseline.go so that file stays
// net/http-free SQL only (lint rule 10). The certificate section no longer has
// a read: P7-5 dropped the panel-side catalog (see certificates below).

import (
	"context"
	"database/sql"
	"strings"
)

// certificates reports that the panel no longer owns the site certificate
// catalog. P7-5 dropped sp_site_certificates, and the node that owns the site
// keeps the certificate metadata in its own database (agent-api §7.6). The
// section keeps its wire shape so the security page still renders, but it must
// not read the panel database for rows that no longer exist. Reading them from
// a node is a later BFF/agent integration, not a panel SQL query.
func (m *Module) certificates() CertificatesStatus {
	return CertificatesStatus{
		Available: false,
		Reason:    "站点证书由节点管理，面板数据库不再保存证书记录",
		Items:     []CertificateInfo{},
	}
}

func (m *Module) twoFactor(ctx context.Context) TwoFactorStatus {
	d := m.config()
	if d.DB == nil {
		return TwoFactorStatus{State: "unknown", Reason: "面板没有可用的数据库句柄"}
	}
	if status, found := authTOTP(ctx, d.DB); found {
		return status
	}
	return usersTwoFactor(ctx, d.DB)
}

// authTOTP reads the now per-account TOTP table. It reports how many accounts
// have completed enrolment rather than the legacy singleton row.
func authTOTP(ctx context.Context, q Queryer) (TwoFactorStatus, bool) {
	var enabledCount, pendingCount int
	err := q.QueryRowContext(ctx, `
		SELECT
		    COALESCE(SUM(CASE WHEN enabled = 1 THEN 1 ELSE 0 END), 0),
		    COALESCE(SUM(CASE WHEN enabled = 0 AND secret_cipher <> '' THEN 1 ELSE 0 END), 0)
		FROM auth_totp`).Scan(&enabledCount, &pendingCount)
	if err != nil {
		if missingTable(err) {
			return TwoFactorStatus{}, false
		}
		return TwoFactorStatus{
			Available: true, State: "unknown",
			Reason: "读取 auth_totp 失败：" + err.Error(),
		}, true
	}
	if enabledCount > 0 {
		return TwoFactorStatus{
			Available: true, State: "enabled", Enabled: true, UsersOn: enabledCount,
		}, true
	}
	reason := "两步验证已实现，但当前未启用"
	if pendingCount > 0 {
		reason = "已生成待确认的 TOTP 密钥，但尚未启用"
	}
	return TwoFactorStatus{Available: true, State: "disabled", Reason: reason}, true
}

func usersTwoFactor(ctx context.Context, q Queryer) TwoFactorStatus {
	columns, err := userColumns(ctx, q)
	if err != nil {
		return TwoFactorStatus{State: "unknown", Reason: "读取 users 表结构失败：" + err.Error()}
	}
	enabledCol := firstColumn(columns, "totp_enabled", "two_factor_enabled", "mfa_enabled")
	secretCol := firstColumn(columns, "totp_secret", "two_factor_secret", "mfa_secret")
	if enabledCol == "" && secretCol == "" {
		return TwoFactorStatus{
			Available: true, State: "not_enabled",
			Reason: "当前登录表没有两步验证字段（功能尚未实现）",
		}
	}
	count, err := countTwoFactor(ctx, q, enabledCol, secretCol)
	if err != nil {
		return TwoFactorStatus{Available: true, State: "unknown", Reason: "读取两步验证状态失败：" + err.Error()}
	}
	if enabledCol == "" {
		return TwoFactorStatus{
			Available: true, State: "unknown", UsersOn: count,
			Reason: "检测到两步验证密钥字段，但没有启用开关；无法判定是否已开启",
		}
	}
	return TwoFactorStatus{
		Available: true, State: stateFor(count), Enabled: count > 0, UsersOn: count,
	}
}

func userColumns(ctx context.Context, q Queryer) (map[string]bool, error) {
	rows, err := q.QueryContext(ctx, `PRAGMA table_info(users)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns := map[string]bool{}
	for rows.Next() {
		var cid, notNull, pk int
		var name, typ string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return nil, err
		}
		columns[strings.ToLower(name)] = true
	}
	return columns, rows.Err()
}

func firstColumn(columns map[string]bool, names ...string) string {
	for _, name := range names {
		if columns[name] {
			return name
		}
	}
	return ""
}

func countTwoFactor(ctx context.Context, q Queryer, enabledCol, secretCol string) (int, error) {
	query := `SELECT COUNT(1) FROM users WHERE ` + enabledCol + ` = 1`
	if enabledCol == "" {
		query = `SELECT COUNT(1) FROM users WHERE ` + secretCol + ` IS NOT NULL AND ` + secretCol + ` != ''`
	}
	var count int
	err := q.QueryRowContext(ctx, query).Scan(&count)
	return count, err
}

func stateFor(count int) string {
	if count > 0 {
		return "enabled"
	}
	return "disabled"
}

func missingTable(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "no such table")
}
