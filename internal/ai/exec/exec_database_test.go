package exec

// The database skills against the agent's routes.

import (
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/ai/agentlink"
)

func TestDatabaseToolsMapToAgentRoutes(t *testing.T) {
	l := &fakeLink{reply: func(c call) agentlink.Response {
		if strings.HasPrefix(c.path, "/v1/database/databases/") {
			return agentlink.Response{Status: http.StatusAccepted,
				Body: []byte(`{"ok":true,"data":{"job_id":"job_1","backup_id":"bak_1"}}`)}
		}
		return agentlink.Response{Status: http.StatusOK, Body: []byte(`{"ok":true,"data":{}}`)}
	}}
	ts := newToolset(t, l)
	if _, err := ts.invoke(t, "database.backup", `{"database_id":"db_1"}`); err != nil {
		t.Fatal(err)
	}
	if c := l.last(); c.path != "/v1/database/databases/db_1/backups" || c.approval.Tool != "database.backup" {
		t.Fatalf("backup = %s %+v", c.path, c.approval)
	}
	out, err := ts.invoke(t, "database.export", `{"database_id":"db_1"}`)
	if err != nil {
		t.Fatal(err)
	}
	if out.(map[string]any)["download_path"] != "/api/v1/database/backups/bak_1/download" {
		t.Fatalf("export = %+v", out)
	}
	if _, err := ts.invoke(t, "database.import", `{"backup_id":"bak_1"}`); err != nil {
		t.Fatal(err)
	}
	if c := l.last(); c.path != "/v1/database/backups/bak_1/restore" ||
		c.approval.Tool != "database.restore" || c.approval.Risk != "destructive" {
		t.Fatalf("restore = %s %+v", c.path, c.approval)
	}
	if !strings.Contains(string(l.last().body), `"confirm":"bak_1"`) {
		t.Fatalf("restore body must repeat the backup id: %s", l.last().body)
	}
	// A relative path is refused before the node sees it.
	before := len(l.calls)
	if _, err := ts.invoke(t, "files.read", `{"path":"etc/passwd"}`); err == nil {
		t.Fatal("relative path accepted")
	}
	if len(l.calls) != before {
		t.Fatal("a rejected path still called the node")
	}
}
