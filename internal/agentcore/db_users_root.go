package agentcore

// SetRootPassword is the SQL half of the one route that may change an engine's
// superuser. It lives apart from db_users.go to keep both files inside the
// architecture line budget; the session and its error mapping are the same.

import (
	"context"

	"saopanel/internal/core/databaserepo"
)

// SetRootPassword changes the engine's superuser. MariaDB may have more than one
// root row (localhost, 127.0.0.1, ::1); each existing row is changed, because a
// reset that leaves one host on the old password is not a reset. A query
// failure falls back to root@localhost, the row every packaged server has.
func (b *sqlDatabaseUserBackend) SetRootPassword(ctx context.Context, password string) error {
	if err := validateDatabasePassword(password); err != nil {
		return err
	}
	switch b.engine {
	case databaserepo.EnginePostgreSQL:
		return b.execSecret(ctx, pgPasswordSQL("postgres", password), "reset root password", false)
	case databaserepo.EngineMariaDB:
		hosts := []string{"localhost"}
		rows, err := b.db.QueryContext(ctx,
			"SELECT Host FROM mysql.user WHERE User = 'root' ORDER BY Host")
		if err == nil {
			var scanned []string
			for rows.Next() {
				var host string
				if scanErr := rows.Scan(&host); scanErr == nil {
					scanned = append(scanned, host)
				}
			}
			_ = rows.Close()
			if len(scanned) > 0 {
				hosts = scanned
			}
		}
		for _, host := range hosts {
			if err := b.execSecret(ctx, mysqlPasswordSQL("root", host, password),
				"reset root password", false); err != nil {
				return err
			}
		}
		return nil
	default:
		return errDatabaseUnsupported
	}
}
