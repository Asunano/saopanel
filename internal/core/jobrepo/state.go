package jobrepo

import (
	"context"
	"database/sql"
	"fmt"
)

// UpdateProgress records what a running job is doing. progress is the caller's
// integer (the API's percentage) and message replaces the previous line; the
// repository does not clamp either. A queued row has no progress to report and
// a terminal one is history, so both are ErrConflict.
func (r *Repo) UpdateProgress(ctx context.Context, id string, progress int, message string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE jobs SET progress = ?, message = ? WHERE id = ? AND status = ?`,
		progress, message, id, string(StatusRunning))
	return r.affected(ctx, r.db, id, res, err)
}

// Finish writes a terminal state and closes the current attempt.
//
// Only a queued or running job can finish; finishing twice, or finishing a row
// that the startup pass already marked interrupted, is ErrConflict. The update
// and the job_attempts row happen in one transaction, so a crash cannot leave
// the attempt saying running after the job says succeeded. A queued job has no
// attempt row; closing zero rows is allowed.
func (r *Repo) Finish(ctx context.Context, id string, status Status, exitCode *int, message string) error {
	if !status.Terminal() {
		return fmt.Errorf("jobrepo: finish job %s: %q is not a terminal status: %w",
			id, status, ErrConflict)
	}
	return r.inTx(ctx, func(tx *sql.Tx) error {
		now := r.nowMillis()
		res, err := tx.ExecContext(ctx, `UPDATE jobs SET
				status = ?, exit_code = ?, message = ?, finished_at = ?
			WHERE id = ? AND status IN (?, ?)`,
			string(status), nullExit(exitCode), message, now, id,
			string(StatusQueued), string(StatusRunning))
		if err := r.affected(ctx, tx, id, res, err); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE job_attempts SET
				status = ?, exit_code = ?, message = ?, finished_at = ?
			WHERE job_id = ? AND attempt = (SELECT attempt FROM jobs WHERE id = ?)`,
			string(status), nullExit(exitCode), message, now, id, id)
		if err != nil {
			return fmt.Errorf("finish attempt of %s: %w", id, err)
		}
		return nil
	})
}

// RequestCancel flags an active job for the killer. It does not change the
// state: the executor still owns the transition to canceled and must finish the
// row itself. A terminal job cannot be cancelled (ErrConflict), and an unknown
// id is ErrNotFound.
func (r *Repo) RequestCancel(ctx context.Context, id string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE jobs SET cancel_requested = 1 WHERE id = ? AND status IN (?, ?)`,
		id, string(StatusQueued), string(StatusRunning))
	return r.affected(ctx, r.db, id, res, err)
}

// MarkInterrupted is the startup pass: every job that was running when the
// agent died is marked interrupted, and its current attempt is closed at the
// same time. It returns how many job rows moved. Calling it again is a no-op
// (zero), which is what makes "run once at startup" safe.
func (r *Repo) MarkInterrupted(ctx context.Context) (int, error) {
	var moved int64
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		now := r.nowMillis()
		_, err := tx.ExecContext(ctx, `UPDATE job_attempts SET
				status = ?, message = ?, finished_at = ?
			WHERE finished_at = 0 AND status = ?
			  AND attempt = (SELECT attempt FROM jobs WHERE id = job_attempts.job_id)
			  AND job_id IN (SELECT id FROM jobs WHERE status = ?)`,
			string(StatusInterrupted), "interrupted by restart", now,
			string(StatusRunning), string(StatusRunning))
		if err != nil {
			return fmt.Errorf("mark attempts interrupted: %w", err)
		}
		res, err := tx.ExecContext(ctx, `UPDATE jobs SET
				status = ?, message = ?, finished_at = ?
			WHERE status = ?`,
			string(StatusInterrupted), "interrupted by restart", now,
			string(StatusRunning))
		if err != nil {
			return fmt.Errorf("mark jobs interrupted: %w", err)
		}
		moved, err = res.RowsAffected()
		if err != nil {
			return fmt.Errorf("mark jobs interrupted: %w", err)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return int(moved), nil
}
