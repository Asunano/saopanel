package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"saopanel/migrations"
)

// TestMigration0040SplitsProvidersIntoChannels builds a database that stopped
// at 0039 with real ai_providers rows, then lets Open apply 0040. The data move
// is the risky part of the channel feature, so it is exercised with data rather
// than only on an empty schema.
func TestMigration0040SplitsProvidersIntoChannels(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "saopanel.db")
	seedLegacyProviderDB(t, path)

	db, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("open after seeding: %v", err)
	}
	defer db.Close()

	var channels int
	if err := db.SQL().QueryRow(`SELECT COUNT(1) FROM ai_channels`).Scan(&channels); err != nil {
		t.Fatalf("count channels: %v", err)
	}
	if channels != 2 {
		t.Fatalf("channels = %d, want 2 (openai endpoint + ollama)", channels)
	}
	var models, enabled int
	if err := db.SQL().QueryRow(`SELECT COUNT(1) FROM ai_models`).Scan(&models); err != nil {
		t.Fatalf("count models: %v", err)
	}
	if err := db.SQL().QueryRow(`SELECT COUNT(1) FROM ai_models WHERE enabled=1`).Scan(&enabled); err != nil {
		t.Fatalf("count enabled: %v", err)
	}
	if models != 3 || enabled != 1 {
		t.Fatalf("models = %d enabled = %d, want 3 and 1", models, enabled)
	}
	var keyLast, model string
	if err := db.SQL().QueryRow(`SELECT c.key_last4, m.model FROM ai_models m
		JOIN ai_channels c ON c.id = m.channel_id WHERE m.model='gpt-4o'`).
		Scan(&keyLast, &model); err != nil {
		t.Fatalf("read migrated model: %v", err)
	}
	if keyLast != "1234" {
		t.Fatalf("channel key_last4 = %q, want 1234", keyLast)
	}
}

// seedLegacyProviderDB writes the schema_migrations rows for 0001..0039 and the
// old ai_providers table with three rows: two models sharing one key on one
// endpoint, and one keyless ollama model. Open then applies only 0040.
func seedLegacyProviderDB(t *testing.T, path string) {
	t.Helper()
	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatalf("open raw: %v", err)
	}
	defer raw.Close()
	names, err := migrations.List()
	if err != nil {
		t.Fatalf("list migrations: %v", err)
	}
	if _, err := raw.Exec(`CREATE TABLE schema_migrations (
		version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	for _, name := range names {
		if name >= "0040" {
			continue
		}
		if _, err := raw.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (?, '2026-01-01T00:00:00Z')`, name); err != nil {
			t.Fatalf("mark %s: %v", name, err)
		}
	}
	createLegacyUsersTable(t, raw)
	createLegacyAIConversationsTable(t, raw)
	if _, err := raw.Exec(`CREATE TABLE ai_providers (
		id TEXT PRIMARY KEY, kind TEXT NOT NULL, base_url TEXT NOT NULL,
		model TEXT NOT NULL, key_cipher TEXT NOT NULL DEFAULT '',
		key_last4 TEXT NOT NULL DEFAULT '', enabled INTEGER NOT NULL DEFAULT 1,
		created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
		thinking TEXT NOT NULL DEFAULT 'auto', reasoning_effort TEXT NOT NULL DEFAULT '',
		context_tokens INTEGER NOT NULL DEFAULT 0, max_output_tokens INTEGER NOT NULL DEFAULT 0)`); err != nil {
		t.Fatalf("create ai_providers: %v", err)
	}
	createLegacyAuditLogsTable(t, raw)
	rows := []struct {
		id, kind, base, model, cipher, last string
		enabled                             int
	}{
		{"aip_1", "openai", "https://api.example.com/v1", "gpt-4o", "cipher-1", "1234", 0},
		{"aip_2", "openai", "https://api.example.com/v1", "gpt-4o-mini", "cipher-2", "1234", 1},
		{"aip_3", "ollama", "http://127.0.0.1:11434/v1", "llama3", "", "", 0},
	}
	for _, r := range rows {
		if _, err := raw.Exec(`INSERT INTO ai_providers
			(id, kind, base_url, model, key_cipher, key_last4, enabled, created_at, updated_at)
			VALUES (?,?,?,?,?,?,?,1000,2000)`,
			r.id, r.kind, r.base, r.model, r.cipher, r.last, r.enabled); err != nil {
			t.Fatalf("insert legacy row %s: %v", r.id, err)
		}
	}
}

// createLegacyUsersTable gives the fake pre-0040 database the users shape the
// password migration (0050) alters. The fixture records earlier versions
// without running their DDL, so this is the one table later migrations read.
func createLegacyUsersTable(t *testing.T, raw *sql.DB) {
	t.Helper()
	if _, err := raw.Exec(`CREATE TABLE users (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		username TEXT NOT NULL UNIQUE,
		password_hash TEXT NOT NULL,
		role TEXT NOT NULL DEFAULT 'admin',
		created_at INTEGER NOT NULL,
		last_login_at INTEGER NOT NULL DEFAULT 0,
		scopes_json TEXT NOT NULL DEFAULT '[]',
		disabled INTEGER NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL DEFAULT 0)`); err != nil {
		t.Fatalf("create users: %v", err)
	}
}

// createLegacyAIConversationsTable gives the fake pre-0040 database the 0022
// shape that 0051 alters. The fixture records earlier versions without running
// their DDL, so every table a later migration touches must exist here.
func createLegacyAIConversationsTable(t *testing.T, raw *sql.DB) {
	t.Helper()
	if _, err := raw.Exec(`CREATE TABLE ai_conversations (
		id TEXT PRIMARY KEY,
		title TEXT NOT NULL DEFAULT '',
		preview TEXT NOT NULL DEFAULT '',
		model TEXT NOT NULL DEFAULT '',
		provider TEXT NOT NULL DEFAULT '',
		items_json TEXT NOT NULL DEFAULT '[]',
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL)`); err != nil {
		t.Fatalf("create ai_conversations: %v", err)
	}
}

// createLegacyAuditLogsTable is 0033's shape, which 0046 reads to backfill
// audit_head. The fixture skips earlier DDL, so the table must exist here.
func createLegacyAuditLogsTable(t *testing.T, raw *sql.DB) {
	t.Helper()
	if _, err := raw.Exec(`CREATE TABLE audit_logs (
		id INTEGER PRIMARY KEY AUTOINCREMENT, ts TEXT NOT NULL,
		actor TEXT NOT NULL DEFAULT '', event TEXT NOT NULL,
		target TEXT NOT NULL DEFAULT '', detail_json TEXT NOT NULL DEFAULT '{}',
		prev_hash TEXT NOT NULL DEFAULT '', hash TEXT NOT NULL)`); err != nil {
		t.Fatalf("create audit_logs: %v", err)
	}
}
