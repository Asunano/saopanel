package store

// P8 tests for migrations/node/0011_upload_sessions.sql: the chunked-upload
// session table. The assertions pin what internal/core/uploadrepo depends on:
// the primary key, the closed-set columns without a CHECK, the chunk size and
// committed prefix, the expiry index, and the absence of foreign keys.

import (
	"context"
	"testing"
)

func TestNodeUploadSessionsTable(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()
	assertNodeTable(t, ctx, db, "upload_sessions")
	assertNoNodeForeignKeys(t, ctx, db, "upload_sessions")
	p3AssertMigrationApplied(t, ctx, db, "0011_upload_sessions.sql")

	var rows int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM upload_sessions`).Scan(&rows); err != nil {
		t.Fatalf("count upload_sessions: %v", err)
	}
	if rows != 0 {
		t.Errorf("fresh node db has %d upload sessions, want 0", rows)
	}
	assertNodeIndex(t, ctx, db, "idx_upload_sessions_expiry", "expires_at")
	assertNodeIndex(t, ctx, db, "idx_upload_sessions_done", "completed_at")
	assertNodeIndex(t, ctx, db, "idx_upload_sessions_node", "node_id")
}

func TestNodeUploadSessionsColumns(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()
	cols := p3Columns(t, ctx, db, "upload_sessions")

	want := map[string]string{
		"id": "TEXT", "node_id": "TEXT", "path": "TEXT", "size": "INTEGER",
		"sha256": "TEXT", "mode": "TEXT", "precondition": "TEXT",
		"expected_etag": "TEXT", "state": "TEXT", "result_json": "TEXT",
		"completed_at": "INTEGER", "chunk_size": "INTEGER",
		"received_bytes": "INTEGER", "temp_path": "TEXT", "actor": "TEXT",
		"approval_id": "TEXT", "created_at": "INTEGER", "updated_at": "INTEGER",
		"expires_at": "INTEGER",
	}
	for name, typ := range want {
		col, ok := cols[name]
		if !ok {
			t.Errorf("upload_sessions.%s missing", name)
			continue
		}
		if col.typ != typ || !col.notNull {
			t.Errorf("upload_sessions.%s = %+v, want %s NOT NULL", name, col, typ)
		}
	}
	if col := cols["id"]; col.pk != 1 {
		t.Errorf("upload_sessions.id pk = %d, want 1", col.pk)
	}
	// A closed set is validated in uploadrepo, never by a CHECK: an added
	// state must not require a table rebuild.
	for _, name := range []string{"state", "precondition"} {
		if got := cols[name].dflt; got != "" {
			t.Errorf("upload_sessions.%s default = %q, want none", name, got)
		}
	}
	// node_id is the agent's own id; there is no 'local' fallback.
	if got := cols["node_id"].dflt; got != "" {
		t.Errorf("upload_sessions.node_id default = %q, want none", got)
	}
	// The committed prefix starts at zero and the optional fields are empty.
	for name, dflt := range map[string]string{
		"sha256": "", "mode": "", "expected_etag": "", "received_bytes": "0",
		"actor": "", "approval_id": "", "result_json": "", "completed_at": "0",
	} {
		if got := cols[name].dflt; got != dflt {
			t.Errorf("upload_sessions.%s default = %q, want %q", name, got, dflt)
		}
	}
}
