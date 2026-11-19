package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"saopanel/internal/core/store"
	"saopanel/internal/jobs/process"
	"saopanel/internal/store/writer"
)

// RunChild is the body of `saopanel job --spec <file>`. It opens the database
// the spec names, streams progress into the row, and returns the job's error.
// The parent decides the terminal status; this process only reports facts.
func RunChild(ctx context.Context, specPath string) error {
	raw, err := os.ReadFile(specPath)
	if err != nil {
		return err
	}
	var cs childSpec
	if err := json.Unmarshal(raw, &cs); err != nil {
		return fmt.Errorf("bad job spec: %w", err)
	}
	if cs.JobID == "" || cs.DBPath == "" || cs.LogPath == "" {
		return fmt.Errorf("bad job spec: missing job_id, db_path or log_path")
	}

	db, err := store.Open(ctx, cs.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()
	w, err := writer.Open(db.SQL(), writer.Options{FlushEvery: 50 * time.Millisecond})
	if err != nil {
		return err
	}
	w.Start(ctx)
	defer w.Close()

	logPath := cs.LogPath
	if !filepath.IsAbs(logPath) {
		logPath = filepath.Join(filepath.Dir(cs.DBPath), logPath)
	}
	logw, err := OpenLog(logPath, LogLimit, LogKeep)
	if err != nil {
		return err
	}
	defer logw.Close()
	lg := log.New(logw, "", log.LstdFlags|log.Lmicroseconds)
	lg.Printf("job %s attempt %d kind=%s target=%s", cs.JobID, cs.Attempt, cs.Kind, cs.Target)

	// rlimit/nice are applied in both modes: under systemd they mirror the
	// cgroup envelope, and in degraded mode they are the only envelope there is.
	if err := process.ApplyLimits(time.Duration(cs.RuntimeMaxSec)*time.Second, 10); err != nil {
		lg.Printf("rlimit/nice: %v", err)
	}

	rep := newReporter(func(pct int, msg string) {
		writeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = w.Exec(writeCtx,
			`UPDATE jobs SET progress=?, message=? WHERE id=? AND status IN ('starting','running')`,
			pct, msg, cs.JobID)
	})
	err = execute(ctx, cs.Spec, rep.Report, logw)
	if err != nil {
		lg.Printf("job %s failed: %v", cs.JobID, err)
		return err
	}
	lg.Printf("job %s finished", cs.JobID)
	return nil
}
