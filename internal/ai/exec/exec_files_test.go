package exec

// The file skills against the agent's routes.

import (
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/ai/agentlink"
)

func TestFileToolsMapToAgentRoutes(t *testing.T) {
	l := &fakeLink{reply: func(c call) agentlink.Response {
		if c.path == "/v1/files/content" {
			return agentlink.Response{Status: http.StatusOK, Body: []byte("server { listen 80; }")}
		}
		if strings.HasPrefix(c.path, "/v1/database/databases/") {
			return agentlink.Response{Status: http.StatusAccepted,
				Body: []byte(`{"ok":true,"data":{"job_id":"job_1","backup_id":"bak_1"}}`)}
		}
		return agentlink.Response{Status: http.StatusOK, Body: []byte(`{"ok":true,"data":{}}`)}
	}}
	ts := newToolset(t, l)
	if v, err := ts.invoke(t, "files.read", `{"path":"/opt/saopanel/www/a/index.html"}`); err != nil {
		t.Fatal(err)
	} else if !strings.Contains(v.(map[string]any)["content"].(string), "listen 80") {
		t.Fatalf("files.read = %+v", v)
	}
	if _, err := ts.invoke(t, "files.upload",
		`{"source_path":"/opt/saopanel/state/ai/attachments/s/a/original.bin","target_path":"/opt/saopanel/www/a"}`); err != nil {
		t.Fatal(err)
	}
	if c := l.last(); c.path != "/v1/files/copy" || c.approval.Tool != "files.copy" {
		t.Fatalf("upload = %s %+v", c.path, c.approval)
	}
	if _, err := ts.invoke(t, "files.extract",
		`{"path":"/opt/saopanel/state/ai/attachments/s/a/original.bin","dest":"/opt/saopanel/www/a"}`); err != nil {
		t.Fatal(err)
	}
	if c := l.last(); c.path != "/v1/files/extract" || c.approval.Tool != "files.extract" {
		t.Fatalf("extract = %s %+v", c.path, c.approval)
	}
	if _, err := ts.invoke(t, "files.archive",
		`{"paths":["/opt/saopanel/www/a"],"dest":"/opt/saopanel/state/ai/a.tar.gz"}`); err != nil {
		t.Fatal(err)
	}
	if c := l.last(); c.path != "/v1/files/compress" || c.approval.Tool != "files.compress" {
		t.Fatalf("archive = %s %+v", c.path, c.approval)
	}
}
