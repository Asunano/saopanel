package writer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func openTestDB(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

func fixture(t *testing.T, o Options) (*Writer, *sql.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "w.db")
	db := openTestDB(t, "file:"+path+"?_pragma=busy_timeout(5000)")
	if _, err := db.Exec(`CREATE TABLE t (id INTEGER PRIMARY KEY, v TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	w, err := Open(db, o)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	w.Start(ctx)
	t.Cleanup(w.Close)
	return w, db
}

func TestBatchesManyWrites(t *testing.T) {
	w, db := fixture(t, Options{Batch: 50, FlushEvery: 5 * time.Millisecond})
	ctx := context.Background()

	var wg sync.WaitGroup
	for i := 0; i < 120; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := w.Exec(ctx, `INSERT INTO t (v) VALUES (?)`, fmt.Sprint(i)); err != nil {
				t.Errorf("insert %d: %v", i, err)
			}
		}(i)
	}
	wg.Wait()

	var n int
	if err := db.QueryRow(`SELECT COUNT(1) FROM t`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 120 {
		t.Fatalf("rows = %d, want 120", n)
	}
	s := w.Stats()
	if s.Writes != 120 || s.Batches >= 120 {
		t.Fatalf("stats = %+v; expected 120 writes in fewer than 120 batches", s)
	}
}

func TestRepeatedFailuresGoReadOnly(t *testing.T) {
	w, _ := fixture(t, Options{MaxFailures: 3, FlushEvery: time.Millisecond})
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		if err := w.Exec(ctx, `INSERT INTO missing_table (v) VALUES (1)`); err == nil {
			t.Fatalf("attempt %d: expected an error", i)
		}
	}
	if !w.ReadOnly() {
		t.Fatal("writer did not degrade after three failed batches")
	}
	if err := w.Exec(ctx, `INSERT INTO t (v) VALUES ('x')`); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("err = %v, want ErrReadOnly", err)
	}
}

func TestRefusesWithoutBusyTimeout(t *testing.T) {
	db := openTestDB(t, "file:"+filepath.Join(t.TempDir(), "x.db"))
	if _, err := Open(db, Options{}); err == nil {
		t.Fatal("Open accepted a database without busy_timeout")
	}
}

func TestCloseDrainsQueuedWrites(t *testing.T) {
	w, db := fixture(t, Options{Batch: 50, FlushEvery: 50 * time.Millisecond})
	ctx := context.Background()
	if err := w.Exec(ctx, `INSERT INTO t (v) VALUES ('last')`); err != nil {
		t.Fatal(err)
	}
	w.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(1) FROM t WHERE v='last'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("drained rows = %d, want 1", n)
	}
}

// TestExecGroupIsAllOrNothing: a group is one transaction, so a failure in the
// second statement leaves the first uncommitted too. That is what keeps a job
// log insert and its metadata update from being visible apart (M2-D).
func TestExecGroupIsAllOrNothing(t *testing.T) {
	w, db := fixture(t, Options{FlushEvery: time.Millisecond})
	ctx := context.Background()

	err := w.ExecGroup(ctx, []Stmt{
		{Query: `INSERT INTO t (v) VALUES ('kept?')`},
		{Query: `INSERT INTO missing_table (v) VALUES (1)`},
	})
	if err == nil {
		t.Fatal("a group with a bad statement reported success")
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(1) FROM t`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("rows = %d after a failed group, want 0", n)
	}

	if err := w.ExecGroup(ctx, []Stmt{
		{Query: `INSERT INTO t (v) VALUES ('a')`},
		{Query: `INSERT INTO t (v) VALUES ('b')`},
	}); err != nil {
		t.Fatalf("group: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(1) FROM t`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("rows = %d after a good group, want 2", n)
	}
}
