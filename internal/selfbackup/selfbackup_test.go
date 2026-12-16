package selfbackup

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func openTestDB(t *testing.T, path, note string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`,
		`INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES ('0001_init.sql', '2026-01-01T00:00:00Z')`,
		`CREATE TABLE IF NOT EXISTS notes (body TEXT NOT NULL)`,
		`DELETE FROM notes`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	if note != "" {
		if _, err := db.Exec(`INSERT INTO notes (body) VALUES (?)`, note); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	return db
}

func readNote(t *testing.T, path string) string {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var body string
	if err := db.QueryRow(`SELECT body FROM notes LIMIT 1`).Scan(&body); err != nil {
		t.Fatal(err)
	}
	return body
}

func testService(t *testing.T, db *sql.DB, dbPath, dir string, now *time.Time) *Service {
	t.Helper()
	svc, err := New(Options{
		DB: db, DBPath: dbPath, Dir: dir, Keep: 2, At: "03:10",
		Enabled: true, Version: "test", Commit: "deadbeef",
		Now: func() time.Time { return *now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestBackupCreatesVerifiedArtifacts(t *testing.T) {
	root := t.TempDir()
	dbPath := filepath.Join(root, "panel.db")
	db := openTestDB(t, dbPath, "hello")
	defer db.Close()
	dir := filepath.Join(root, "backups")
	now := time.Date(2026, 12, 1, 3, 10, 0, 0, time.UTC)
	svc := testService(t, db, dbPath, dir, &now)
	b, err := svc.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", ".sha256", ".json"} {
		if _, err := os.Stat(b.Path + suffix); err != nil {
			t.Fatalf("missing %s: %v", suffix, err)
		}
	}
	if b.Size == 0 || b.SHA256 == "" || b.Schema != "0001_init.sql" {
		t.Fatalf("backup = %+v", b)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(b.Path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("backup mode = %o, want 600", perm)
		}
	}
	if got := readNote(t, b.Path); got != "hello" {
		t.Fatalf("backup note = %q", got)
	}
	list, err := svc.List()
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v err=%v", list, err)
	}
}

func TestBackupRetentionKeepsNewest(t *testing.T) {
	root := t.TempDir()
	dbPath := filepath.Join(root, "panel.db")
	db := openTestDB(t, dbPath, "hello")
	defer db.Close()
	dir := filepath.Join(root, "backups")
	now := time.Date(2026, 12, 1, 3, 10, 0, 0, time.UTC)
	svc := testService(t, db, dbPath, dir, &now)
	for i := 0; i < 3; i++ {
		now = now.Add(time.Second)
		if _, err := svc.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	list, err := svc.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("list = %d, want 2", len(list))
	}
}

func TestRestoreRejectsTamperedBackup(t *testing.T) {
	root := t.TempDir()
	dbPath := filepath.Join(root, "panel.db")
	db := openTestDB(t, dbPath, "live")
	dir := filepath.Join(root, "backups")
	now := time.Date(2026, 12, 1, 3, 10, 0, 0, time.UTC)
	svc := testService(t, db, dbPath, dir, &now)
	b, err := svc.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	raw, err := os.ReadFile(b.Path)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)/2] ^= 0xff
	if err := os.WriteFile(b.Path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = Restore(context.Background(), RestoreOptions{
		From: b.Path, Yes: true, DBPath: dbPath, StateDir: root,
		BackupDir: dir, Now: func() time.Time { return now },
	})
	if err == nil {
		t.Fatal("tampered backup was restored")
	}
}

func TestRestoreReplacesAndKeepsSafetyCopy(t *testing.T) {
	root := t.TempDir()
	dbPath := filepath.Join(root, "panel.db")
	db := openTestDB(t, dbPath, "old")
	dir := filepath.Join(root, "backups")
	now := time.Date(2026, 12, 1, 3, 10, 0, 0, time.UTC)
	svc := testService(t, db, dbPath, dir, &now)
	b, err := svc.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE notes SET body = 'new'`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	result, err := Restore(context.Background(), RestoreOptions{
		From: b.Path, Yes: true, DBPath: dbPath, StateDir: root,
		BackupDir: dir, Now: func() time.Time { return now.Add(time.Hour) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := readNote(t, dbPath); got != "old" {
		t.Fatalf("restored note = %q, want old", got)
	}
	if result.Safety == "" {
		t.Fatal("no pre-restore safety copy was reported")
	}
	if _, err := os.Stat(result.Safety); err != nil {
		t.Fatalf("safety copy missing: %v", err)
	}
}

func TestRecoverRefusesHealthyDatabase(t *testing.T) {
	root := t.TempDir()
	dbPath := filepath.Join(root, "panel.db")
	db := openTestDB(t, dbPath, "old")
	dir := filepath.Join(root, "backups")
	now := time.Date(2026, 12, 1, 3, 10, 0, 0, time.UTC)
	svc := testService(t, db, dbPath, dir, &now)
	b, err := svc.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	_, err = Restore(context.Background(), RestoreOptions{
		From: b.Path, Recover: true, Yes: true, DBPath: dbPath,
		StateDir: root, BackupDir: dir, Now: func() time.Time { return now },
	})
	if err == nil {
		t.Fatal("recover overwrote a healthy database")
	}
}

func TestRunningMarkerBlocksRestore(t *testing.T) {
	root := t.TempDir()
	dbPath := filepath.Join(root, "panel.db")
	db := openTestDB(t, dbPath, "old")
	dir := filepath.Join(root, "backups")
	now := time.Date(2026, 12, 1, 3, 10, 0, 0, time.UTC)
	svc := testService(t, db, dbPath, dir, &now)
	b, err := svc.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	stopA, err := MarkRunning(root, "panel-a")
	if err != nil {
		t.Fatal(err)
	}
	defer stopA()
	stopB, err := MarkRunning(root, "panel-b")
	if err != nil {
		t.Fatal(err)
	}
	defer stopB()
	if !Running(root) {
		t.Fatal("heartbeat did not mark the panel as running")
	}

	// B stops first; A is still live, so restore must still refuse. This is the
	// shared-root regression: the old single marker was deleted by B's stop.
	stopB()
	if !Running(root) {
		t.Fatal("B's stop cleared A's liveness marker")
	}
	if err := restoreFrom(root, dbPath, dir, b.Path, now); err == nil {
		t.Fatal("restore ran while panel A was still marked running")
	}

	// The other direction: restart B, stop A, and restore must still refuse.
	stopB2, err := MarkRunning(root, "panel-b")
	if err != nil {
		t.Fatal(err)
	}
	defer stopB2()
	stopA()
	if !Running(root) {
		t.Fatal("A's stop cleared B's liveness marker")
	}
	if err := restoreFrom(root, dbPath, dir, b.Path, now); err == nil {
		t.Fatal("restore ran while panel B was still marked running")
	}

	stopB2()
	if Running(root) {
		t.Fatal("Running = true after both panels stopped")
	}
	if err := restoreFrom(root, dbPath, dir, b.Path, now.Add(time.Minute)); err != nil {
		t.Fatalf("restore after both stopped: %v", err)
	}
}

func restoreFrom(root, dbPath, dir, from string, now time.Time) error {
	_, err := Restore(context.Background(), RestoreOptions{
		From: from, Yes: true,
		DBPath: dbPath, StateDir: root, BackupDir: dir,
		Now: func() time.Time { return now },
	})
	return err
}

func TestRestoreCreatesFreshSecretsDirectory(t *testing.T) {
	root := t.TempDir()
	dbPath := filepath.Join(root, "panel.db")
	db := openTestDB(t, dbPath, "old")
	dir := filepath.Join(root, "backups")
	key := filepath.Join(root, "auth.key")
	if err := os.WriteFile(key, []byte("totp-key-material"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 3, 10, 0, 0, time.UTC)
	svc, err := New(Options{
		DB: db, DBPath: dbPath, Dir: dir, AuthKeyPath: key,
		Version: "test", Commit: "deadbeef", Keep: 2, At: "03:10",
		Enabled: true, Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := svc.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	db.Close()

	fresh := t.TempDir()
	result, err := Restore(context.Background(), RestoreOptions{
		From: b.Path, Yes: true, DBPath: filepath.Join(fresh, "state", "saopanel.db"),
		StateDir: filepath.Join(fresh, "state"), BackupDir: dir,
		AuthKeyPath: filepath.Join(fresh, "state", "secrets", "auth.key"),
		Now:         func() time.Time { return now.Add(time.Hour) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.AuthKey {
		t.Fatal("auth key was not reported as restored")
	}
	got, err := os.ReadFile(filepath.Join(fresh, "state", "secrets", "auth.key"))
	if err != nil || string(got) != "totp-key-material" {
		t.Fatalf("auth key = %q err=%v", got, err)
	}
}

// The panel backup contract includes panel.yaml, not only the database and the
// auth key. The standard <root>/state + <root>/etc layout is derived from the
// database path, so the CLI does not need another flag.
func TestBackupAndRestoreIncludePanelConfig(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	etcDir := filepath.Join(root, "etc")
	for _, dir := range []string{stateDir, etcDir} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	dbPath := filepath.Join(stateDir, "saopanel.db")
	cfgPath := filepath.Join(etcDir, "panel.yaml")
	if err := os.WriteFile(cfgPath, []byte("http:\n  port: 8080\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	db := openTestDB(t, dbPath, "old")
	dir := filepath.Join(root, "backups")
	now := time.Date(2026, 12, 1, 3, 10, 0, 0, time.UTC)
	svc, err := New(Options{
		DB: db, DBPath: dbPath, Dir: dir, Keep: 2, At: "03:10",
		Enabled: true, Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := svc.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(b.Path + ".panel.yaml")
	if err != nil || string(raw) != "http:\n  port: 8080\n" {
		t.Fatalf("backup config = %q err=%v", raw, err)
	}
	db.Close()

	if err := os.WriteFile(cfgPath, []byte("http:\n  port: 9999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := Restore(context.Background(), RestoreOptions{
		From: b.Path, Yes: true, DBPath: dbPath, StateDir: stateDir,
		BackupDir: dir, Now: func() time.Time { return now.Add(time.Hour) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Config || result.SafetyCfg == "" {
		t.Fatalf("config restore = %+v", result)
	}
	got, err := os.ReadFile(cfgPath)
	if err != nil || string(got) != "http:\n  port: 8080\n" {
		t.Fatalf("restored config = %q err=%v", got, err)
	}
	if _, err := os.Stat(result.SafetyCfg); err != nil {
		t.Fatalf("config safety copy missing: %v", err)
	}
}
