package jobrepo

import (
	"context"
	"database/sql"
	"fmt"
)

// terminalStatuses is the SQL spelling of Status.Terminal(). It is a constant
// because three statements in Retain must agree on it.
const terminalStatuses = `('interrupted','succeeded','failed','canceled','timeout')`

// Retain deletes old terminal jobs and returns how many job rows it removed.
// "keep" is a count, not an age: the newest keep terminal rows survive, ordered
// by finished_at then created_at then id, and everything terminal before that
// floor goes. keep <= 0 clears the whole terminal history. Queued and running
// rows are never deleted.
//
// The cascade is manual: 0006_jobs.sql has no foreign keys, because a
// REFERENCES clause on an agent-owned table protects nothing across the panel
// database and the repository is the only writer. Logs go first, then attempts,
// then the job: an interrupted purge leaves a job whose log is gone rather than
// a log whose job is gone.
func (r *Repo) Retain(ctx context.Context, keep int) (int, error) {
	if keep < 0 {
		keep = 0
	}
	doomed := `status IN ` + terminalStatuses + ` AND id NOT IN (
		SELECT id FROM jobs WHERE status IN ` + terminalStatuses + `
		ORDER BY finished_at DESC, created_at DESC, id DESC LIMIT ?)`

	var removed int64
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		for _, child := range []string{"job_logs", "job_attempts"} {
			if _, err := tx.ExecContext(ctx,
				`DELETE FROM `+child+` WHERE job_id IN (SELECT id FROM jobs WHERE `+doomed+`)`,
				keep); err != nil {
				return fmt.Errorf("retain %s: %w", child, err)
			}
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM jobs WHERE `+doomed, keep)
		if err != nil {
			return fmt.Errorf("retain jobs: %w", err)
		}
		removed, err = res.RowsAffected()
		if err != nil {
			return fmt.Errorf("retain jobs: %w", err)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return int(removed), nil
}
