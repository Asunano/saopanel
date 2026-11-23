package logs

// Reading primitives: bounded tails, incremental reads, the fixed-argv journal
// query and the error fingerprinter. Nothing here reads a whole file.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// tailLines is the first screen of a 10MB log (05 §M1-B).
	tailLines = 200
	// maxLines caps any query, including the API's `lines` argument.
	maxLines = 2000
	// chunk is how far back each read goes while looking for newlines.
	chunk = 32 << 10
	// journalCap bounds journalctl output; -n already bounds it, this is a
	// belt-and-braces cap for a line that never ends.
	journalCap = 4 << 20
	// analyticsWindow is the default tail window for access summaries. It is
	// deliberately bytes, not lines: one very long request line must not make
	// the reader walk the whole file.
	analyticsWindow    = 4 << 20
	maxAnalyticsWindow = 8 << 20
)

// tailFile returns the last n lines and the file size they end at. It walks
// backwards in 32KB chunks, so a 10MB file costs O(n) memory, not O(file).
func tailFile(path string, n int) ([]string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	size := info.Size()
	if n <= 0 || n > maxLines {
		n = tailLines
	}
	var buf []byte
	pos := size
	newlines := 0
	for pos > 0 && newlines <= n {
		step := int64(chunk)
		if pos-step < 0 {
			step = pos
		}
		pos -= step
		part := make([]byte, step)
		if _, err := f.ReadAt(part, pos); err != nil && !errors.Is(err, io.EOF) {
			return nil, 0, err
		}
		buf = append(part, buf...)
		newlines = bytes.Count(buf, []byte{'\n'})
	}
	lines := splitLines(string(buf))
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines, size, nil
}

// readTailWindow returns the last max bytes of a file as complete lines. It is
// the bounded reader used by analytics; the caller can ask for 2–8 MiB.
func readTailWindow(path string, max int64) ([]string, error) {
	if max <= 0 {
		max = analyticsWindow
	}
	if max > maxAnalyticsWindow {
		max = maxAnalyticsWindow
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	start := info.Size() - max
	if start < 0 {
		start = 0
	}
	buf := make([]byte, info.Size()-start)
	if len(buf) == 0 {
		return nil, nil
	}
	if _, err := f.ReadAt(buf, start); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if start > 0 {
		if i := bytes.IndexByte(buf, '\n'); i >= 0 {
			buf = buf[i+1:]
		}
	}
	return splitLines(string(buf)), nil
}

// readFrom returns everything appended after offset, capped at headLimit bytes.
// A file that shrank (rotation/truncation) reports offset 0 so the caller can
// re-tail from the end.
func readFrom(path string, offset int64) ([]string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, offset, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, offset, err
	}
	if info.Size() < offset {
		return nil, 0, nil
	}
	if info.Size() == offset {
		return nil, offset, nil
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, offset, err
	}
	buf, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil {
		return nil, offset, err
	}
	return splitLines(string(buf)), offset + int64(len(buf)), nil
}

func splitLines(s string) []string {
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// journalArgs builds the only journalctl argv this panel ever runs: no shell,
// no format string, one optional unit and a validated since.
func journalArgs(unit, since string, n int) ([]string, error) {
	if n <= 0 || n > maxLines {
		n = tailLines
	}
	args := []string{"--no-pager", "--output=short-iso", "-n", strconv.Itoa(n)}
	if since != "" {
		if err := validSince(since); err != nil {
			return nil, err
		}
		args = append(args, "--since="+since)
	}
	if unit != "" {
		args = append(args, "-u", unit)
	}
	return args, nil
}

var sincePattern = regexp.MustCompile(`^[0-9A-Za-z:+. \-]{1,40}$`)

// validSince accepts the shapes journalctl accepts for --since and nothing that
// could be mistaken for an option.
func validSince(s string) error {
	if !sincePattern.MatchString(s) {
		return fmt.Errorf("invalid since %q", s)
	}
	return nil
}

func journalQuery(ctx context.Context, unit, since string, n int) ([]string, error) {
	args, err := journalArgs(unit, since, n)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "journalctl", args...)
	var out bytes.Buffer
	cmd.Stdout = &limitedWriter{buf: &out, left: journalCap}
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("journalctl: %w", err)
	}
	return splitLines(out.String()), nil
}

type limitedWriter struct {
	buf  *bytes.Buffer
	left int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if w.left <= 0 {
		return len(p), nil
	}
	if len(p) > w.left {
		p = p[:w.left]
	}
	w.left -= len(p)
	return w.buf.Write(p)
}

// ---- error aggregation ----

var (
	reStamp = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}[T ][0-9:.,+ -]+`)
	reHex   = regexp.MustCompile(`\b[0-9a-f]{8,}\b`)
	// Digits are replaced even when glued to a unit ("30s", "1.2ms"): two
	// occurrences of the same timeout must land in one bucket.
	reNum   = regexp.MustCompile(`[0-9]+`)
	reSpace = regexp.MustCompile(`\s+`)
)

// fingerprint strips the parts that differ between two occurrences of the same
// error: the timestamp, ids, numbers and whitespace.
func fingerprint(line string) string {
	s := reStamp.ReplaceAllString(line, "")
	s = reHex.ReplaceAllString(s, "<id>")
	s = reNum.ReplaceAllString(s, "<n>")
	s = reSpace.ReplaceAllString(strings.TrimSpace(s), " ")
	if len(s) > 160 {
		s = s[:160]
	}
	return s
}

type bucket struct {
	Fingerprint string `json:"fingerprint"`
	Count       int    `json:"count"`
	Sample      string `json:"sample"`
}

// aggregate groups lines by fingerprint, biggest group first.
func aggregate(lines []string, top int) []bucket {
	if top <= 0 || top > 100 {
		top = 20
	}
	counts := make(map[string]*bucket)
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		fp := fingerprint(line)
		b, ok := counts[fp]
		if !ok {
			b = &bucket{Fingerprint: fp, Sample: line}
			counts[fp] = b
		}
		b.Count++
	}
	out := make([]bucket, 0, len(counts))
	for _, b := range counts {
		out = append(out, *b)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Fingerprint < out[j].Fingerprint
	})
	if len(out) > top {
		out = out[:top]
	}
	return out
}

// filterSince drops file lines that start with an ISO timestamp older than
// since. Lines without a parseable prefix are kept: a stack trace belongs to
// the error above it.
func filterSince(lines []string, since string) []string {
	if since == "" {
		return lines
	}
	cut, err := time.Parse(time.RFC3339, since)
	if err != nil {
		return lines
	}
	out := lines[:0]
	for _, line := range lines {
		ts := reStamp.FindString(line)
		if ts == "" {
			out = append(out, line)
			continue
		}
		if t, err := time.Parse("2006-01-02T15:04:05", strings.TrimSpace(ts)[:19]); err == nil && t.Before(cut) {
			continue
		}
		out = append(out, line)
	}
	return out
}
