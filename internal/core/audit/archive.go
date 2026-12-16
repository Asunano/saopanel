package audit

// Audit retention: rows older than the retention window are copied to a
// monthly JSONL gzip before they are deleted. The order is deliberate: the
// archive is written and read back first; only then does the DELETE run.

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"saopanel/internal/core/panellock"
)

// ArchiveInfo is one monthly archive on disk.
type ArchiveInfo struct {
	Month    string    `json:"month"`
	File     string    `json:"file"`
	Bytes    int64     `json:"bytes"`
	Modified time.Time `json:"modified"`
}

// ArchiveReport is the result of one retention pass.
type ArchiveReport struct {
	StartedAt time.Time     `json:"started_at"`
	Months    []string      `json:"months,omitempty"`
	Rows      int           `json:"rows"`
	Pruned    []string      `json:"pruned,omitempty"`
	Archives  []ArchiveInfo `json:"archives"`
}

var archiveName = regexp.MustCompile(`^\d{4}-\d{2}\.jsonl\.gz$`)

// The archive deletes shared rows and appends shared files. With two panels on
// one DB each runs this loop, so a DB lock makes exactly one of them the runner
// per pass. The TTL is a crash bound, not a runtime lease: a holder that dies
// leaves the row until it expires.
const (
	auditArchiveLockName = "audit_archive"
	auditArchiveLockTTL  = 6 * time.Hour
)

// Archive moves every row older than the retention window into monthly files.
func (s *SQLSink) Archive(ctx context.Context) (ArchiveReport, error) {
	report := ArchiveReport{StartedAt: time.Now().UTC()}
	if s.archive == "" {
		return report, fmt.Errorf("audit archive directory is not configured")
	}
	if err := os.MkdirAll(s.archive, 0o700); err != nil {
		return report, err
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -s.retain)
	months, err := s.oldMonths(ctx, cutoff)
	if err != nil {
		return report, err
	}
	for _, month := range months {
		n, err := s.archiveMonth(ctx, month, cutoff)
		if err != nil {
			s.log.Error("audit archive month failed", "month", month, "err", err)
			continue
		}
		report.Months = append(report.Months, month)
		report.Rows += n
	}
	report.Pruned = s.pruneArchives(cutoff)
	report.Archives = s.ArchiveStats()
	return report, nil
}

func (s *SQLSink) oldMonths(ctx context.Context, cutoff time.Time) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT substr(ts,1,7) FROM audit_logs WHERE ts < ? GROUP BY 1 ORDER BY 1`,
		cutoff.UTC().Format(tsLayout))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var month string
		if err := rows.Scan(&month); err != nil {
			return nil, err
		}
		out = append(out, month)
	}
	return out, rows.Err()
}

func (s *SQLSink) archiveMonth(ctx context.Context, month string, cutoff time.Time) (int, error) {
	final := filepath.Join(s.archive, month+".jsonl.gz")
	tmp := final + fmt.Sprintf(".tmp-%d", os.Getpid())
	_ = os.Remove(tmp)
	n, err := s.writeMonth(ctx, month, cutoff, tmp)
	if err != nil {
		_ = os.Remove(tmp)
		return 0, err
	}
	if n == 0 {
		_ = os.Remove(tmp)
		return 0, nil
	}
	if err := appendArchive(final, tmp); err != nil {
		_ = os.Remove(tmp)
		return 0, err
	}
	if err := verifyGzip(final); err != nil {
		return 0, fmt.Errorf("archive %s is unreadable: %w", final, err)
	}
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM audit_logs WHERE ts < ? AND substr(ts,1,7) = ?`,
		cutoff.UTC().Format(tsLayout), month)
	if err != nil {
		return 0, err
	}
	if deleted, err := res.RowsAffected(); err == nil && deleted != int64(n) {
		s.log.Warn("audit archive row count changed", "month", month, "archived", n, "deleted", deleted)
	}
	return n, nil
}

func (s *SQLSink) writeMonth(ctx context.Context, month string, cutoff time.Time, path string) (int, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, ts, actor, event, target, detail_json, prev_hash, hash
		 FROM audit_logs WHERE ts < ? AND substr(ts,1,7) = ? ORDER BY id ASC`,
		cutoff.UTC().Format(tsLayout), month)
	if err != nil {
		return 0, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		rows.Close()
		return 0, err
	}
	zw := gzip.NewWriter(f)
	n := 0
	var writeErr error
	for rows.Next() {
		var r Row
		var detail string
		if err := rows.Scan(&r.ID, &r.TS, &r.Actor, &r.Event, &r.Target, &detail, &r.PrevHash, &r.Hash); err != nil {
			writeErr = err
			break
		}
		r.Detail = json.RawMessage(detail)
		line, err := json.Marshal(r)
		if err != nil {
			writeErr = err
			break
		}
		if _, err := zw.Write(append(line, '\n')); err != nil {
			writeErr = err
			break
		}
		n++
	}
	if err := rows.Err(); err != nil && writeErr == nil {
		writeErr = err
	}
	// The connection pool has exactly one connection: the SELECT must be
	// closed before any DELETE can run.
	rows.Close()
	if err := zw.Close(); err != nil && writeErr == nil {
		writeErr = err
	}
	if err := f.Sync(); err != nil && writeErr == nil {
		writeErr = err
	}
	if err := f.Close(); err != nil && writeErr == nil {
		writeErr = err
	}
	return n, writeErr
}

// appendArchive appends a valid gzip stream to an existing one. Concatenated
// gzip members are valid and every reader handles them; this avoids rewriting
// a month file that may already hold years of rows.
func appendArchive(final, tmp string) error {
	if _, err := os.Stat(final); errors.Is(err, os.ErrNotExist) {
		return os.Rename(tmp, final)
	}
	src, err := os.Open(tmp)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(final, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return err
	}
	if err := dst.Sync(); err != nil {
		dst.Close()
		return err
	}
	if err := dst.Close(); err != nil {
		return err
	}
	return os.Remove(tmp)
}

func verifyGzip(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return fmt.Errorf("archive is empty")
	}
	zr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer zr.Close()
	_, err = io.Copy(io.Discard, io.LimitReader(zr, 1<<10))
	return err
}

// pruneArchives removes whole monthly files older than the retention window.
// The current month is never pruned.
func (s *SQLSink) pruneArchives(cutoff time.Time) []string {
	entries, err := os.ReadDir(s.archive)
	if err != nil {
		return nil
	}
	var removed []string
	for _, e := range entries {
		if e.IsDir() || !archiveName.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.ModTime().Before(cutoff) {
			continue
		}
		path := filepath.Join(s.archive, e.Name())
		if verifyGzip(path) != nil {
			s.log.Warn("audit archive left in place: unreadable", "path", path)
			continue
		}
		if err := os.Remove(path); err == nil {
			removed = append(removed, path)
		}
	}
	return removed
}

// ArchiveStats lists the monthly archives newest first.
func (s *SQLSink) ArchiveStats() []ArchiveInfo {
	entries, err := os.ReadDir(s.archive)
	if err != nil {
		return nil
	}
	var out []ArchiveInfo
	for _, e := range entries {
		if e.IsDir() || !archiveName.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, ArchiveInfo{
			Month: strings.TrimSuffix(e.Name(), ".jsonl.gz"), File: e.Name(),
			Bytes: info.Size(), Modified: info.ModTime(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Month > out[j].Month })
	return out
}

// RetentionDays is the configured window, used by the audit page.
func (s *SQLSink) RetentionDays() int { return s.retain }

// ArchiveDir is where monthly files live.
func (s *SQLSink) ArchiveDir() string { return s.archive }

// archiveLoop runs once a day at 03:30 local. The first tick after startup is
// enough: a panel restarted at noon archives on the next hourly tick only when
// the clock has passed 03:30, which this check enforces.
func (s *SQLSink) archiveLoop(ctx context.Context) {
	if s.archive == "" {
		return
	}
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	var last time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			at := time.Date(now.Year(), now.Month(), now.Day(), 3, 30, 0, 0, now.Location())
			if now.Before(at) || (!last.IsZero() && !last.Before(at)) {
				continue
			}
			// Only mark the day's slot after a pass actually ran. A loser
			// (another panel holds the lock) or a failed pass must be able to
			// retry on the next hourly tick instead of waiting a day.
			if s.archiveLocked(ctx) {
				last = now
			}
		}
	}
}

// archiveLocked runs one archive pass only if this process wins the
// audit_archive row. It reports whether the pass ran; a loser skips quietly and
// the next hourly tick tries again.
func (s *SQLSink) archiveLocked(ctx context.Context) bool {
	lock, ok, err := panellock.TryAcquire(ctx, s.db,
		auditArchiveLockName, s.lockHolder, auditArchiveLockTTL)
	if err != nil {
		s.log.Error("audit archive lock failed", "err", err)
		return false
	}
	if !ok {
		s.log.Debug("audit archive skipped: another panel holds the lock")
		return false
	}
	defer func() {
		if err := lock.Release(ctx); err != nil {
			s.log.Warn("audit archive unlock failed", "err", err)
		}
	}()
	if _, err := s.Archive(ctx); err != nil {
		s.log.Error("audit archive failed", "err", err)
		return false
	}
	return true
}
