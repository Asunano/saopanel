package main

// `saopanel-agent run-job --spec <file>`: the body of a job scope child
// (M2-C). The agent starts it under saopanel-jobs.slice; it prints one JSONL
// frame per progress report, log line and final result. It never dials the
// panel: the only way out is stdout.

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"

	"saopanel/internal/jobs"
)

const maxChildLine = 4096

func runJobCommand(args []string) error {
	fs := flag.NewFlagSet("saopanel-agent run-job", flag.ContinueOnError)
	specPath := fs.String("spec", "", "absolute path to the job spec")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *specPath == "" {
		return errors.New("run-job: --spec is required")
	}
	spec, err := jobs.ReadDetachedSpec(*specPath)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, spec.Timeout())
	defer cancel()

	out := newFrameWriter(spec.JobID)
	defer out.closeWriter()
	err = jobs.RunDetached(ctx, spec, out.progress, out.logs())
	code, msg := jobs.CodeOf(err)
	out.emit(jobs.DetachedFrame{Type: jobs.FrameResult, ID: spec.JobID, OK: err == nil, Code: code, Msg: msg})
	if err != nil {
		return fmt.Errorf("job %s: %s", spec.JobID, msg)
	}
	return nil
}

// frameWriter serialises frames: a command's stdout, its stderr and the
// installer's logger can all write at once.
type frameWriter struct {
	mu  sync.Mutex
	enc *json.Encoder
	id  string
	buf *lineBuffer
}

func newFrameWriter(id string) *frameWriter {
	w := &frameWriter{enc: json.NewEncoder(os.Stdout), id: id}
	w.buf = &lineBuffer{w: w}
	return w
}

func (w *frameWriter) emit(f jobs.DetachedFrame) {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.enc.Encode(f)
}

// progress is the ReportFunc the job body calls.
func (w *frameWriter) progress(pct int, msg string) {
	w.emit(jobs.DetachedFrame{Type: jobs.FrameProgress, ID: w.id, Percent: pct, Message: msg})
}

// logs returns the writer the job body logs to.
func (w *frameWriter) logs() *lineBuffer { return w.buf }

func (w *frameWriter) closeWriter() { w.buf.Flush() }

// lineBuffer turns arbitrary writes into one frame per line, capped so a
// single runaway line cannot blow up the panel's storage.
type lineBuffer struct {
	w    *frameWriter
	mu   sync.Mutex
	part strings.Builder
}

func (b *lineBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, r := range string(p) {
		if r == '\n' {
			b.flushLocked()
			continue
		}
		if b.part.Len() < maxChildLine {
			b.part.WriteRune(r)
		}
	}
	return len(p), nil
}

func (b *lineBuffer) Flush() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.flushLocked()
}

func (b *lineBuffer) flushLocked() {
	line := strings.TrimSuffix(b.part.String(), "\r")
	b.part.Reset()
	if line == "" {
		return
	}
	b.w.emit(jobs.DetachedFrame{Type: jobs.FrameLog, ID: b.w.id,
		Level: "info", Stream: "stdout", Line: line})
}
