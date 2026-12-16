package history

// The access_mode column must exist on an upgraded panel database and every
// pre-existing conversation must read as the workspace default.

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"saopanel/internal/core/store"
	"saopanel/migrations"
)

func TestAccessModeMigrationUpgradesLegacyConversations(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	seedPreAccessModeDB(t, path)

	db, err := store.Open(ctx, path)
	if err != nil {
		t.Fatalf("open upgraded db: %v", err)
	}
	defer db.Close()

	var mode string
	if err := db.SQL().QueryRow(
		`SELECT access_mode FROM ai_conversations WHERE id='sess_old'`).Scan(&mode); err != nil {
		t.Fatalf("read access_mode after migration: %v", err)
	}
	if mode != "workspace" {
		t.Fatalf("legacy row access_mode = %q, want workspace", mode)
	}
	var applied int
	if err := db.SQL().QueryRow(
		`SELECT COUNT(1) FROM schema_migrations WHERE version LIKE '0053_%'`).Scan(&applied); err != nil {
		t.Fatal(err)
	}
	if applied != 1 {
		t.Fatalf("0053 migration recorded %d times, want 1", applied)
	}
}

// seedPreAccessModeDB writes a database stuck at 0052 with one old conversation.
func seedPreAccessModeDB(t *testing.T, path string) {
	t.Helper()
	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatalf("open raw: %v", err)
	}
	names, err := migrations.List()
	if err != nil {
		t.Fatalf("list migrations: %v", err)
	}
	if _, err := raw.Exec(`CREATE TABLE schema_migrations (
		version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	for _, name := range names {
		if name >= "0053" {
			continue
		}
		if _, err := raw.Exec(`INSERT INTO schema_migrations (version, applied_at)
			VALUES (?, '2026-01-01T00:00:00Z')`, name); err != nil {
			t.Fatalf("mark %s: %v", name, err)
		}
	}
	if _, err := raw.Exec(`CREATE TABLE ai_conversations (
		id TEXT PRIMARY KEY,
		title TEXT NOT NULL DEFAULT '',
		preview TEXT NOT NULL DEFAULT '',
		model TEXT NOT NULL DEFAULT '',
		provider TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT 'done',
		items_json TEXT NOT NULL DEFAULT '[]',
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL)`); err != nil {
		t.Fatalf("create legacy conversations: %v", err)
	}
	if _, err := raw.Exec(`INSERT INTO ai_conversations
		(id, title, model, provider, status, items_json, created_at, updated_at)
		VALUES ('sess_old', '旧对话', 'm', 'p', 'done', '[]', 1000, 2000)`); err != nil {
		t.Fatalf("insert legacy row: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
}
