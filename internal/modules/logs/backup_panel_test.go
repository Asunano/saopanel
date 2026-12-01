package logs

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/selfbackup"
)

func panelBackupService(t *testing.T) *selfbackup.Service {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "panel.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, stmt := range []string{
		`CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`,
		`INSERT INTO schema_migrations (version, applied_at) VALUES ('0038_per_user_totp.sql', '2026-01-01T00:00:00Z')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	svc, err := selfbackup.New(selfbackup.Options{
		DB: db, DBPath: dbPath, Dir: filepath.Join(dir, "backups"),
		Enabled: false, Now: time.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestBackupPanelRunAndList(t *testing.T) {
	m := New(Deps{})
	m.SetBackups(panelBackupService(t))

	out, err := backupTool(t, m, "backup.panel").Call(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	res, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("panel result = %T", out)
	}
	name, _ := res["name"].(string)
	if name == "" || res["created_at"] == nil {
		t.Fatalf("panel backup = %+v", res)
	}
	if size, _ := res["size"].(int64); size <= 0 {
		t.Fatalf("panel size = %v", res["size"])
	}

	listOut, err := backupTool(t, m, "backup.list").Call(
		context.Background(), json.RawMessage(`{"kind":"panel"}`))
	if err != nil {
		t.Fatal(err)
	}
	lr := listOut.(backupListResult)
	if lr.Kind != "panel" || lr.Source != "selfbackup" || lr.Count != 1 {
		t.Fatalf("panel list = %+v", lr)
	}
}

func TestBackupPanelDefaultsToListPanel(t *testing.T) {
	m := New(Deps{})
	m.SetBackups(panelBackupService(t))
	out, err := backupTool(t, m, "backup.list").Call(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if lr := out.(backupListResult); lr.Kind != "panel" {
		t.Fatalf("default kind = %q", lr.Kind)
	}
}

func TestBackupPanelUnavailable(t *testing.T) {
	m := New(Deps{})
	if _, err := backupTool(t, m, "backup.panel").Call(
		context.Background(), json.RawMessage(`{}`)); backupCode(err) != "backup_unavailable" {
		t.Fatalf("panel code = %q", backupCode(err))
	}
	if _, err := backupTool(t, m, "backup.list").Call(
		context.Background(), json.RawMessage(`{"kind":"panel"}`)); backupCode(err) != "backup_unavailable" {
		t.Fatalf("list code = %q", backupCode(err))
	}
}
