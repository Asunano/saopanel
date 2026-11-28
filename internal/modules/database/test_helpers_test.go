package database

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/store"
	"saopanel/internal/store/writer"
)

type recordingSink struct {
	mu     sync.Mutex
	events []audit.Event
}

func (r *recordingSink) Emit(_ context.Context, ev audit.Event) {
	r.mu.Lock()
	r.events = append(r.events, ev)
	r.mu.Unlock()
}

func (r *recordingSink) has(event string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ev := range r.events {
		if ev.Event == event {
			return true
		}
	}
	return false
}

func captureAudit(t *testing.T) *recordingSink {
	t.Helper()
	sink := &recordingSink{}
	audit.SetSink(sink)
	t.Cleanup(func() { audit.SetSink(audit.NewLogSink(nil)) })
	return sink
}

type harness struct {
	module    *Module
	dataDir   string
	targetDir string
	target    string
	panelDB   *store.DB
	writer    *writer.Writer
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	return newHarnessAt(t, time.Now)
}

// newHarnessAt lets a test own the clock, which the trash expiry needs.
func newHarnessAt(t *testing.T, now func() time.Time) *harness {
	t.Helper()
	dir := t.TempDir()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(dir, "saopanel.db"))
	if err != nil {
		t.Fatalf("open panel db: %v", err)
	}
	w, err := writer.Open(db.SQL(), writer.Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		db.Close()
		t.Fatalf("open writer: %v", err)
	}
	w.Start(ctx)
	targetDir := filepath.Join(dir, "targets")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatalf("mkdir targets: %v", err)
	}
	target := filepath.Join(targetDir, "app.db")
	createTargetDB(t, target)
	m := New(Deps{
		DB: db.SQL(), Writer: w, DataDir: dir,
		AppsRoot: filepath.Join(dir, "apps"), AllowDirs: []string{targetDir},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: now,
	})
	if err := m.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	h := &harness{module: m, dataDir: dir, targetDir: targetDir, target: target, panelDB: db, writer: w}
	t.Cleanup(func() {
		w.Close()
		db.Close()
	})
	return h
}

func createTargetDB(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteFileURI(path))
	if err != nil {
		t.Fatalf("open target: %v", err)
	}
	defer db.Close()
	ddl := []string{
		`CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT NOT NULL, password TEXT, token TEXT)`,
		`CREATE INDEX idx_users_name ON users(name)`,
		`CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT)`,
		`CREATE VIEW user_names AS SELECT id, name FROM users`,
		`INSERT INTO users (name, password, token) VALUES ('alice', 'hunter2', 'eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.signature')`,
		`INSERT INTO users (name, password, token) VALUES ('bob', 'swordfish', 'sk-abcdefghijklmnop')`,
	}
	for _, q := range ddl {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("target ddl: %v", err)
		}
	}
	for i := 1; i <= 250; i++ {
		if _, err := db.Exec(`INSERT INTO notes (id, body) VALUES (?, ?)`, i, "note"); err != nil {
			t.Fatalf("target rows: %v", err)
		}
	}
	if _, err := db.Exec(`ANALYZE`); err != nil {
		t.Fatalf("analyze: %v", err)
	}
}

func (h *harness) register(t *testing.T) Source {
	t.Helper()
	src, err := h.module.RegisterSource(context.Background(), RegisterInput{
		ID: "app", Engine: "sqlite", DisplayName: "App DB", SQLitePath: h.target,
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	return src
}

func waitFor(t *testing.T, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition did not become true")
}
