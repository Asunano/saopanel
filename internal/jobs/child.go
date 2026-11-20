package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"saopanel/internal/core/rt"
	"saopanel/internal/core/store"
	"saopanel/internal/jobs/process"
	"saopanel/internal/store/writer"
)

// RunChild is the body of `saopanel job --spec <file>`. It opens the database
// the spec names, streams progress into the row, and returns the job's error.
// The parent decides the terminal status; this process only reports facts.
func RunChild(ctx context.Context, specPath string) error {
	cs, err := readChildSpec(specPath)
	if err != nil {
		return err
	}
	return runChildSpec(ctx, cs)
}

// readChildSpec parses the file the parent wrote for this attempt.
func readChildSpec(specPath string) (childSpec, error) {
	raw, err := os.ReadFile(specPath)
	if err != nil {
		return childSpec{}, err
	}
	var cs childSpec
	if err := json.Unmarshal(raw, &cs); err != nil {
		return childSpec{}, fmt.Errorf("bad job spec: %w", err)
	}
	if cs.JobID == "" || cs.DBPath == "" || cs.LogPath == "" {
		return childSpec{}, fmt.Errorf("bad job spec: missing job_id, db_path or log_path")
	}
	return cs, nil
}

// runChildSpec is one attempt: open the database and the log, report progress,
// run the work.
func runChildSpec(ctx context.Context, cs childSpec) error {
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

	logw, err := openChildLog(cs)
	if err != nil {
		return err
	}
	defer logw.Close()
	// The same lines the file gets also go into job_logs, which is what the API
	// serves: the file is for the operator on the box, the table for the panel.
	st := NewStore(db.SQL(), w)
	batch := NewLogBatcher(st, slog.Default())
	rt.Go("child.logs", func(ctx context.Context) { batch.Start(ctx) })
	defer batch.Forget(cs.JobID)
	tail := &logTail{file: logw, batch: batch, jobID: cs.JobID}
	defer tail.flush()
	lg := log.New(tail, "", log.LstdFlags|log.Lmicroseconds)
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
	// The command's own output goes through the tail as well: it is the part of the
	// log anyone actually reads, and handing execute the raw file skipped job_logs
	// entirely (a task printing 30000 lines stored two).
	err = execute(ctx, cs, rep.Report, tail)
	if err != nil {
		lg.Printf("job %s failed: %v", cs.JobID, err)
		return err
	}
	lg.Printf("job %s finished", cs.JobID)
	return nil
}

// logTail writes each line to the job's log file and to job_logs. The file is
// read by whoever is on the box; the table is what the panel's log view queries.
type logTail struct {
	file  io.Writer
	batch *LogBatcher
	jobID string
	mu    sync.Mutex
	part  []byte
}

func (t *logTail) Write(p []byte) (int, error) {
	t.mu.Lock()
	t.part = append(t.part, p...)
	for {
		i := bytes.IndexByte(t.part, '\n')
		if i < 0 {
			break
		}
		line := string(t.part[:i])
		t.part = t.part[i+1:]
		t.batch.Append(t.jobID, "info", "stdout", line)
	}
	t.mu.Unlock()
	return t.file.Write(p)
}

// flush writes the unterminated last line, if any.
func (t *logTail) flush() {
	t.mu.Lock()
	rest := strings.TrimSpace(string(t.part))
	t.part = nil
	t.mu.Unlock()
	if rest != "" {
		t.batch.Append(t.jobID, "info", "stdout", rest)
	}
}

// openChildLog opens the job's log file next to the database.
func openChildLog(cs childSpec) (*Rotating, error) {
	logPath := cs.LogPath
	if !filepath.IsAbs(logPath) {
		logPath = filepath.Join(filepath.Dir(cs.DBPath), logPath)
	}
	return OpenLog(logPath, LogLimit, LogKeep)
}
