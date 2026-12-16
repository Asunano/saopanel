// Package panellock provides DB-backed single-runner locks for background work
// that is not safe to run twice against a shared panel database (P8-6).
//
// The locks are advisory and short-lived: a holder inserts its identity with
// an expiry, the loser gets ok=false, and the holder deletes the row when the
// pass ends. A crashed holder leaves the row until expires_at; that is the
// documented residual. Nothing here authorises a user write — the node writer
// lease (node_writer_leases) remains the only write lease.
package panellock

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

// DefaultTTL bounds how long a crashed holder can block the next pass.
const DefaultTTL = time.Hour

// Lock is a held row in panel_locks. Release is idempotent.
type Lock struct {
	db       *sql.DB
	name     string
	holder   string
	released atomic.Bool
}

var holderSeq atomic.Uint64

// Holder builds a process-unique identity for one lock. Hostname and pid make
// it legible; the sequence keeps two sinks in one process from sharing an
// identity (the holder match is what lets Release delete a row).
func Holder(panelID string) string {
	host, _ := os.Hostname()
	panelID = strings.TrimSpace(panelID)
	if panelID == "" {
		panelID = "panel"
	}
	return fmt.Sprintf("%s@%s/%d/%d", panelID, host, os.Getpid(), holderSeq.Add(1))
}

// TryAcquire inserts or takes over an expired row. ok=false means another live
// holder owns the name and the caller must skip this pass.
//
// The upsert is a single SQLite write transaction: two processes racing for
// the same name cannot both observe an expired row and both win.
func TryAcquire(ctx context.Context, db *sql.DB, name, holder string, ttl time.Duration) (*Lock, bool, error) {
	if db == nil {
		return nil, false, fmt.Errorf("panellock: database handle is required")
	}
	name = strings.TrimSpace(name)
	holder = strings.TrimSpace(holder)
	if name == "" || holder == "" {
		return nil, false, fmt.Errorf("panellock: name and holder are required")
	}
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	now := time.Now().Unix()
	res, err := db.ExecContext(ctx, `INSERT INTO panel_locks (name, holder, expires_at)
		VALUES (?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET
			holder     = excluded.holder,
			expires_at = excluded.expires_at
		WHERE panel_locks.expires_at <= ?`,
		name, holder, time.Now().Add(ttl).Unix(), now)
	if err != nil {
		return nil, false, fmt.Errorf("panellock: acquire %s: %w", name, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, false, fmt.Errorf("panellock: acquire %s: %w", name, err)
	}
	if n == 0 {
		return nil, false, nil
	}
	return &Lock{db: db, name: name, holder: holder}, true, nil
}

// Release deletes this holder's row. A row taken over by another holder is
// left alone: holder is part of the DELETE, so a late release cannot steal the
// new owner's lock.
func (l *Lock) Release(ctx context.Context) error {
	if l == nil || l.released.Swap(true) {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := l.db.ExecContext(rctx,
		`DELETE FROM panel_locks WHERE name = ? AND holder = ?`, l.name, l.holder); err != nil {
		return fmt.Errorf("panellock: release %s: %w", l.name, err)
	}
	return nil
}
