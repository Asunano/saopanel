package agentcore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/cronrepo"
)

func TestSystemCronLine(t *testing.T) {
	line, err := systemCronLine(cronrepo.Task{
		ID: "backup", Expr: "0 3 * * *", Command: "tar czf /tmp/a.tgz /srv/a%", RunAs: "root", Type: "shell",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `0 3 * * * root tar czf /tmp/a.tgz /srv/a\% # saopanel:backup`
	if line != want {
		t.Fatalf("line = %q, want %q", line, want)
	}
}

func TestSystemCronLineRejectsTypedAndNewline(t *testing.T) {
	for _, task := range []cronrepo.Task{
		{ID: "url", Expr: "0 3 * * *", Type: "url", Command: "https://example.com"},
		{ID: "bad", Expr: "0 3 * * *", Type: "shell", Command: "echo\nevil"},
		{ID: "bad id", Expr: "0 3 * * *", Type: "shell", Command: "true"},
	} {
		if _, err := systemCronLine(task); err == nil {
			t.Fatalf("task %+v accepted", task)
		}
	}
	if strings.Contains(systemCronLineMust(t), "\n") {
		t.Fatal("line must stay one line")
	}
}

func systemCronLineMust(t *testing.T) string {
	t.Helper()
	line, err := systemCronLine(cronrepo.Task{ID: "ok", Expr: "@reboot", Type: "shell", Command: "true"})
	if err != nil {
		t.Fatal(err)
	}
	return line
}

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "saopanel-cron-*")
	if err != nil {
		panic(err)
	}
	cronDropinPath = filepath.Join(dir, "saopanel")
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
