package security

import (
	"context"
	"time"
)

// LoginRecords reads authenticated sessions, newest first. The query never
// selects token_hash, and the response carries the session public id only.
func (m *Module) LoginRecords(ctx context.Context, limit int) (LoginList, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	d := m.config()
	if d.DB == nil {
		return LoginList{}, coded(CodeLoginsUnavailable, "面板没有可用的数据库句柄")
	}
	rows, err := d.DB.QueryContext(ctx, `SELECT s.public_id, u.username, s.ip,
		s.user_agent, s.created_at, s.last_seen, s.restricted
		FROM sessions s JOIN users u ON u.id = s.user_id
		ORDER BY s.created_at DESC LIMIT ?`, limit)
	if err != nil {
		return LoginList{}, coded(CodeLoginsUnavailable, "读取登录记录失败："+err.Error())
	}
	defer rows.Close()
	out := LoginList{Entries: []LoginRecord{}}
	for rows.Next() {
		var (
			record     LoginRecord
			created    int64
			lastSeen   int64
			restricted int
		)
		if err := rows.Scan(&record.SessionID, &record.Username, &record.IP,
			&record.UserAgent, &created, &lastSeen, &restricted); err != nil {
			return LoginList{}, coded(CodeLoginsUnavailable, "解析登录记录失败："+err.Error())
		}
		record.CreatedAt = time.Unix(created, 0).UTC()
		record.LastSeen = time.Unix(lastSeen, 0).UTC()
		record.Restricted = restricted != 0
		out.Entries = append(out.Entries, record)
	}
	if err := rows.Err(); err != nil {
		return LoginList{}, coded(CodeLoginsUnavailable, "读取登录记录失败："+err.Error())
	}
	out.Count = len(out.Entries)
	return out, nil
}
