package state

// Opening the database from a job child.
//
// The child is a separate process with the same database path; WAL lets both
// processes write, the single-writer rule is what keeps them from interleaving
// (the child writes through its own Store, exactly like the parent).

import (
	"context"
	"database/sql"

	_ "modernc.org/sqlite"
)

// OpenForJob opens the panel database for a job child. The caller closes it.
func OpenForJob(ctx context.Context, path string) (*Store, func(), error) {
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, func() {}, err
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, func() {}, err
	}
	store := New(db, nil, nil)
	return store, func() { db.Close() }, nil
}
