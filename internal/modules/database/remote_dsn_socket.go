package database

import (
	"strings"

	mysql "github.com/go-sql-driver/mysql"
)

// mysqlUnixURIConfig accepts the URL spelling the panel uses for a local
// managed server: mysql://saopanel@unix(/run/saopanel/<app>/mysqld.sock)/mysql.
// The unix(...) location is not general URL syntax, so it is recognised before
// mysqlURIConfig would split it at the first slash and turn the socket path
// into a database name. Registration still rejects the resulting non-tcp
// config; only parseAdminDSN allows it, after checkAdminSocket.
func mysqlUnixURIConfig(rest string) (*mysql.Config, bool) {
	at := strings.LastIndex(rest, "@")
	if at < 0 {
		return nil, false
	}
	userinfo, location := rest[:at], rest[at+1:]
	if !strings.HasPrefix(location, "unix(") {
		return nil, false
	}
	end := strings.IndexByte(location, ')')
	if end < len("unix(") {
		return nil, false
	}
	tail := location[end+1:]
	if !strings.HasPrefix(tail, "/") || strings.ContainsAny(tail, "?&") {
		return nil, false
	}
	user, pass, _ := strings.Cut(userinfo, ":")
	cfg := mysql.NewConfig()
	cfg.Net = "unix"
	cfg.Addr = location[len("unix("):end]
	cfg.User = decodeURLPart(user)
	cfg.Passwd = decodeURLPart(pass)
	cfg.DBName = decodeURLPart(tail[1:])
	return cfg, true
}
