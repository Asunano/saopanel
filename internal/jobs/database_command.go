package jobs

import (
	"os"
	"strings"

	"saopanel/pkg/protocol"
)

func dumpCommand(d *protocol.DatabaseRun) (string, []string) {
	switch d.Engine {
	case "mysql":
		args := mysqlConnectionArgs(d)
		args = append(args,
			"--single-transaction", "--quick", "--skip-lock-tables",
			"--no-tablespaces", "--routines", "--events", "--databases", d.Database,
		)
		return dumpTool(d), args
	case "postgres":
		args := postgresConnectionArgs(d)
		args = append(args,
			"--dbname="+d.Database, "--no-owner", "--no-privileges",
			"--clean", "--if-exists", "--format=plain",
		)
		return dumpTool(d), args
	default:
		return "", nil
	}
}

func importCommand(d *protocol.DatabaseRun) (string, []string) {
	switch d.Engine {
	case "mysql":
		args := mysqlConnectionArgs(d)
		args = append(args, "--database="+d.Database)
		return importTool(d), args
	case "postgres":
		args := postgresConnectionArgs(d)
		args = append(args,
			"--dbname="+d.Database, "-v", "ON_ERROR_STOP=1",
		)
		return importTool(d), args
	default:
		return "", nil
	}
}

func databaseSocketMode(d *protocol.DatabaseRun) bool {
	return d != nil && strings.TrimSpace(d.Socket) != ""
}

func dumpTool(d *protocol.DatabaseRun) string {
	if d != nil && strings.TrimSpace(d.DumpBin) != "" {
		return d.DumpBin
	}
	if d != nil && d.Engine == "postgres" {
		return "pg_dump"
	}
	return "mysqldump"
}

func importTool(d *protocol.DatabaseRun) string {
	if d != nil && strings.TrimSpace(d.ImportBin) != "" {
		return d.ImportBin
	}
	if d != nil && d.Engine == "postgres" {
		return "psql"
	}
	return "mysql"
}

func mysqlConnectionArgs(d *protocol.DatabaseRun) []string {
	if databaseSocketMode(d) {
		return []string{
			"--socket=" + d.Socket,
			"--protocol=socket",
			"--user=" + d.User,
		}
	}
	return []string{"--host=" + d.Host, "--port=" + d.Port, "--user=" + d.User}
}

func postgresConnectionArgs(d *protocol.DatabaseRun) []string {
	if databaseSocketMode(d) {
		return []string{"--host=" + d.Socket, "--username=" + d.User}
	}
	return []string{"--host=" + d.Host, "--port=" + d.Port, "--username=" + d.User}
}

func databaseEnv(d *protocol.DatabaseRun, password string) []string {
	env := append([]string{}, os.Environ()...)
	if databaseSocketMode(d) {
		// Peer/socket authentication must not inherit a stale password from the
		// panel process either; strip both client variables.
		out := make([]string, 0, len(env))
		for _, value := range env {
			if strings.HasPrefix(value, "MYSQL_PWD=") || strings.HasPrefix(value, "PGPASSWORD=") {
				continue
			}
			out = append(out, value)
		}
		return out
	}
	switch d.Engine {
	case "mysql":
		env = append(env, "MYSQL_PWD="+password)
	case "postgres":
		env = append(env, "PGPASSWORD="+password)
	}
	return env
}
