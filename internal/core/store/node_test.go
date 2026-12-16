package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestOpenNodeAppliesMigrationsIdempotently covers the fresh-install path P1
// cares about: a missing state/node.db is created, the three infrastructure
// tables and the agent schema_migrations row exist, and a restart does not
// re-apply 0001_init.sql.
func TestOpenNodeAppliesMigrationsIdempotently(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "node.db")

	db, err := OpenNode(ctx, path)
	if err != nil {
		t.Fatalf("open node: %v", err)
	}
	assertNodeSchema(t, ctx, db)
	if err := db.Close(); err != nil {
		t.Fatalf("close node: %v", err)
	}

	db2, err := OpenNode(ctx, path)
	if err != nil {
		t.Fatalf("reopen node: %v", err)
	}
	defer db2.Close()
	assertNodeSchema(t, ctx, db2)

	// The row must exist exactly once after the second open; that is what makes
	// restarts idempotent rather than "CREATE TABLE happened to be IF NOT EXISTS".
	var applied int
	if err := db2.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM schema_migrations WHERE version = '0001_init.sql'`).Scan(&applied); err != nil {
		t.Fatalf("count 0001_init.sql: %v", err)
	}
	if applied != 1 {
		t.Fatalf("0001_init.sql applied %d times, want 1", applied)
	}
}

func assertNodeSchema(t *testing.T, ctx context.Context, db *DB) {
	t.Helper()
	for _, name := range []string{"audit_logs", "approval_consumed", "idempotency_keys"} {
		var typ string
		err := db.SQL().QueryRowContext(ctx,
			`SELECT type FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&typ)
		if err != nil {
			t.Fatalf("table %s missing: %v", name, err)
		}
		if typ != "table" {
			t.Fatalf("%s type = %q, want table", name, typ)
		}
	}

	// audit_logs also exists in the panel DB; node_id/client_id are what make
	// this the node-side chain rather than a copy of 0033.
	rows, err := db.SQL().QueryContext(ctx, `PRAGMA table_info(audit_logs)`)
	if err != nil {
		t.Fatalf("table_info(audit_logs): %v", err)
	}
	cols := map[string]bool{}
	for rows.Next() {
		var (
			cid       int
			name      string
			typ       string
			notNull   int
			dfltValue any
			pk        int
		)
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dfltValue, &pk); err != nil {
			rows.Close()
			t.Fatalf("scan table_info(audit_logs): %v", err)
		}
		cols[name] = true
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("close table_info(audit_logs): %v", err)
	}
	for _, want := range []string{
		"id", "ts", "actor", "client_id", "node_id", "event",
		"target", "detail_json", "prev_hash", "hash",
	} {
		if !cols[want] {
			t.Errorf("audit_logs.%s missing", want)
		}
	}

	var applied int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM schema_migrations WHERE version = '0001_init.sql'`).Scan(&applied); err != nil {
		t.Fatalf("lookup 0001_init.sql: %v", err)
	}
	if applied != 1 {
		t.Fatalf("0001_init.sql applied %d times, want 1", applied)
	}
}

func TestOpenNodeSetsWAL(t *testing.T) {
	db := openNodeForTest(t)

	var mode string
	if err := db.SQL().QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatalf("journal_mode: %v", err)
	}
	if mode != "wal" {
		t.Fatalf("journal_mode = %q, want wal", mode)
	}
}

// TestOpenNodeTimeColumnTypes pins the deadline representation: the audit
// chain keeps panel-style RFC3339 TEXT, while approval/idempotency expiry is
// INTEGER unix milliseconds (agent-api §4.6.1, ownership §2.7.3/§2.7.5).
func TestOpenNodeTimeColumnTypes(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()

	for table, want := range map[string]map[string]string{
		"audit_logs":        {"ts": "TEXT"},
		"approval_consumed": {"consumed_at": "INTEGER", "exp": "INTEGER"},
		"idempotency_keys":  {"created_at": "INTEGER", "expires_at": "INTEGER"},
	} {
		got := nodeColumnTypes(t, ctx, db, table)
		for col, typ := range want {
			if got[col] != typ {
				t.Errorf("%s.%s type = %q, want %s", table, col, got[col], typ)
			}
		}
	}
}

// TestApprovalConsumedPrimaryKey pins the replay-protection key: the same jti
// from two panels must coexist, a repeat from the same client must fail. A
// single-column jti primary key would reject the second panel's legitimate
// approval (agent-api §4.6.1, ownership §2.7.3).
func TestApprovalConsumedPrimaryKey(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()

	insert := func(clientID, jti string) error {
		_, err := db.SQL().ExecContext(ctx, `INSERT INTO approval_consumed
			(jti, approval_id, client_id, node_id, tool, args_hash, consumed_at, exp)
			VALUES (?, 'ap_1', ?, 'nd_1', 'file.write', 'sha256:args', 1000, 2000)`,
			jti, clientID)
		return err
	}

	if err := insert("client_a", "jti_shared"); err != nil {
		t.Fatalf("insert client_a: %v", err)
	}
	if err := insert("client_b", "jti_shared"); err != nil {
		t.Fatalf("insert client_b with the same jti: %v", err)
	}
	if err := insert("client_a", "jti_shared"); err == nil {
		t.Fatal("duplicate (client_id, jti) accepted, want primary key violation")
	}

	var n int
	if err := db.SQL().QueryRow(`SELECT COUNT(1) FROM approval_consumed`).Scan(&n); err != nil {
		t.Fatalf("count approval_consumed: %v", err)
	}
	if n != 2 {
		t.Fatalf("approval_consumed rows = %d, want 2", n)
	}
}

// TestIdempotencyKeysUniqueScope pins the five-column scope. Two panels (or two
// methods/targets) must not swallow each other's retries, while an exact repeat
// must collide so the middleware can replay the first response
// (agent-api §6.1, ownership §2.7.5).
func TestIdempotencyKeysUniqueScope(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()

	insert := func(nodeID, clientID, method, target, key string) error {
		_, err := db.SQL().ExecContext(ctx, `INSERT INTO idempotency_keys
			(node_id, client_id, method, request_target, idempotency_key,
			 body_sha256, request_id, status_code, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, 'sha256:body', 'req_1', 0, 1000, 2000)`,
			nodeID, clientID, method, target, key)
		return err
	}

	if err := insert("nd_1", "client_a", "POST", "/v1/files/write", "key-1"); err != nil {
		t.Fatalf("insert first key: %v", err)
	}
	if err := insert("nd_1", "client_a", "POST", "/v1/files/write", "key-1"); err == nil {
		t.Fatal("duplicate (node_id, client_id, method, request_target, idempotency_key) accepted")
	}
	// Each of the other scope columns must be enough to separate two rows.
	for name, args := range map[string][5]string{
		"different client": {"nd_1", "client_b", "POST", "/v1/files/write", "key-1"},
		"different method": {"nd_1", "client_a", "PUT", "/v1/files/write", "key-1"},
		"different target": {"nd_1", "client_a", "POST", "/v1/files/delete", "key-1"},
		"different node":   {"nd_2", "client_a", "POST", "/v1/files/write", "key-1"},
	} {
		a := args
		if err := insert(a[0], a[1], a[2], a[3], a[4]); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestOpenDoesNotCreateAgentTables keeps the two databases separate: opening
// the panel DB must not apply migrations/node. audit_logs exists in both
// databases by design, and the panel's 0001_init.sql shares the node
// migration's basename, so isolation is asserted on the agent-only tables.
func TestOpenDoesNotCreateAgentTables(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatalf("open panel: %v", err)
	}
	defer db.Close()

	for _, name := range []string{"approval_consumed", "idempotency_keys"} {
		var n int
		if err := db.SQL().QueryRowContext(ctx,
			`SELECT COUNT(1) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&n); err != nil {
			t.Fatalf("lookup %s: %v", name, err)
		}
		if n != 0 {
			t.Errorf("panel DB has agent table %s", name)
		}
	}
}

func openNodeForTest(t *testing.T) *DB {
	t.Helper()
	db, err := OpenNode(context.Background(), filepath.Join(t.TempDir(), "node.db"))
	if err != nil {
		t.Fatalf("open node: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close node: %v", err)
		}
	})
	return db
}

// nodeColumnTypes maps column name to declared type for one node table.
func nodeColumnTypes(t *testing.T, ctx context.Context, db *DB, table string) map[string]string {
	t.Helper()
	rows, err := db.SQL().QueryContext(ctx, fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		t.Fatalf("table_info(%s): %v", table, err)
	}
	defer rows.Close()

	out := map[string]string{}
	for rows.Next() {
		var (
			cid       int
			name      string
			typ       string
			notNull   int
			dfltValue any
			pk        int
		)
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dfltValue, &pk); err != nil {
			t.Fatalf("scan table_info(%s): %v", table, err)
		}
		out[name] = typ
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate table_info(%s): %v", table, err)
	}
	return out
}

// TestOpenNodeFileModes pins the file permissions P1-7/A9 requires: the agent
// DB is 0600 whatever the umask, and a state directory this package creates is
// 0700. A state/ that already exists — the panel's is often 0750 — keeps its
// mode, because the agent must not narrow a directory it did not create.
func TestOpenNodeFileModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix permission bits")
	}
	ctx := context.Background()

	t.Run("creates state 0700 and db 0600", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "state")
		path := filepath.Join(dir, "node.db")
		db, err := OpenNode(ctx, path)
		if err != nil {
			t.Fatalf("open node: %v", err)
		}
		defer db.Close()
		assertMode(t, path, 0o600)
		assertMode(t, dir, 0o700)
	})

	t.Run("existing parent keeps its mode", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "state")
		if err := os.Mkdir(dir, 0o750); err != nil {
			t.Fatalf("mkdir state: %v", err)
		}
		if err := os.Chmod(dir, 0o750); err != nil {
			t.Fatalf("chmod state: %v", err)
		}
		path := filepath.Join(dir, "node.db")
		db, err := OpenNode(ctx, path)
		if err != nil {
			t.Fatalf("open node: %v", err)
		}
		defer db.Close()
		assertMode(t, path, 0o600)
		assertMode(t, dir, 0o750)
	})

	t.Run("reopen tightens an existing db", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "node.db")
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatalf("create db: %v", err)
		}
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatalf("chmod db: %v", err)
		}
		db, err := OpenNode(ctx, path)
		if err != nil {
			t.Fatalf("open node: %v", err)
		}
		defer db.Close()
		assertMode(t, path, 0o600)
	})
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := fi.Mode().Perm(); got != want {
		t.Fatalf("%s mode = %04o, want %04o", path, got, want)
	}
}
