package jobs

// P9-2 M-4: the child's whole-instance command. A schema dump names its
// database; an instance dump must not, and PostgreSQL switches to pg_dumpall.

import (
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func TestWholeInstanceDumpCommand(t *testing.T) {
	mysql := &protocol.DatabaseRun{Engine: "mysql", AllDatabases: true,
		Host: "127.0.0.1", Port: "3306", User: "root"}
	tool, args := dumpCommand(mysql)
	joined := strings.Join(args, " ")
	if tool != "mysqldump" || !strings.Contains(joined, "--all-databases") ||
		strings.Contains(joined, "--databases ") {
		t.Fatalf("mysql instance command = %s %s", tool, joined)
	}

	pg := &protocol.DatabaseRun{Engine: "postgres", AllDatabases: true,
		Host: "127.0.0.1", Port: "5432", User: "postgres"}
	tool, args = dumpCommand(pg)
	joined = strings.Join(args, " ")
	if tool != "pg_dumpall" || strings.Contains(joined, "--dbname") {
		t.Fatalf("postgres instance command = %s %s", tool, joined)
	}

	// An explicit binary (the packaged client) still wins.
	pg.DumpBin = "/opt/saopanel/bin/pg_dumpall"
	if tool, _ := dumpCommand(pg); tool != pg.DumpBin {
		t.Fatalf("explicit pg_dumpall path ignored: %s", tool)
	}
}
