package audit

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
)

// TestTwoSQLSinksOneChain is the P8-6 audit regression: two panel processes
// (two handles, two sinks) emit concurrently against one DB. Before the
// audit_head lock each sink appended from its own cached prev, so the chain
// forked. Every row must now link to the previous row, the head must equal the
// last row, and a restart must continue from that head.
func TestTwoSQLSinksOneChain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.db")
	db1 := openAuditDBFile(t, path)
	db2 := openAuditDBFile(t, path)

	sinkA, err := NewSQLSink(SQLOptions{DB: db1, PanelID: "panel-a"})
	if err != nil {
		t.Fatal(err)
	}
	sinkB, err := NewSQLSink(SQLOptions{DB: db2, PanelID: "panel-b"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sinkA.Start(ctx)
	sinkB.Start(ctx)

	const perSink = 120
	var wg sync.WaitGroup
	for i := 0; i < perSink; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			sinkA.Emit(ctx, Event{Event: fmt.Sprintf("a.%03d", i), Actor: "panel-a"})
		}(i)
		go func(i int) {
			defer wg.Done()
			sinkB.Emit(ctx, Event{Event: fmt.Sprintf("b.%03d", i), Actor: "panel-b"})
		}(i)
	}
	wg.Wait()
	sinkA.Close()
	sinkB.Close()

	verifyAuditChain(t, db1, 2*perSink)

	// Restart continuity: the new sink has no cached head and must link to the
	// committed audit_head row.
	sinkC, err := NewSQLSink(SQLOptions{DB: db1, PanelID: "panel-a"})
	if err != nil {
		t.Fatal(err)
	}
	ctxC, cancelC := context.WithCancel(context.Background())
	sinkC.Start(ctxC)
	sinkC.Emit(ctxC, Event{Event: "a.restart", Actor: "panel-a"})
	sinkC.Close()
	cancelC()
	verifyAuditChain(t, db1, 2*perSink+1)
}

// verifyAuditChain checks the whole table, not just the newest rows: a fork can
// be hidden by a later correct append if only the tail is inspected.
func verifyAuditChain(t *testing.T, db *sql.DB, wantRows int) {
	t.Helper()
	rows, err := db.Query(`SELECT id, prev_hash, hash FROM audit_logs ORDER BY id ASC`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	prev := ""
	count := 0
	var lastID int64
	for rows.Next() {
		var id int64
		var gotPrev, hash string
		if err := rows.Scan(&id, &gotPrev, &hash); err != nil {
			t.Fatal(err)
		}
		if gotPrev != prev {
			t.Fatalf("row %d prev_hash = %q, want %q (chain forked)", id, gotPrev, prev)
		}
		prev = hash
		lastID = id
		count++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if count != wantRows {
		t.Fatalf("audit rows = %d, want %d", count, wantRows)
	}
	var head string
	if err := db.QueryRow(`SELECT hash FROM audit_head WHERE id = 1`).Scan(&head); err != nil {
		t.Fatal(err)
	}
	if head != prev {
		t.Fatalf("audit_head = %q, last row %d hash = %q", head, lastID, prev)
	}
}
