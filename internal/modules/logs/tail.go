package logs

// Reading primitives: bounded tails, incremental reads, the fixed-argv journal
// query and the error fingerprinter. Nothing here reads a whole file.

import (
	"bufio"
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

// scanTailWindow walks the last max bytes of a file line by line. It is the
// bounded reader used by analytics: the caller can ask for 2–8 MiB, but the
// panel never holds that window (or a slice of every line) in memory at once.
//
// A file larger than max starts in the middle of a line, so the first partial
// line is discarded. The line count includes every complete line in the
// window, parseable or not, which is what the summary reports.
func scanTailWindow(path string, max int64, fn func(string)) (int, error) {
	if max <= 0 {
		max = analyticsWindow
	}
	if max > maxAnalyticsWindow {
		max = maxAnalyticsWindow
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	start := info.Size() - max
	if start < 0 {
		start = 0
	}
	if info.Size() == start {
		return 0, nil
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return 0, err
	}
	reader := bufio.NewReaderSize(f, 64<<10)
	if start > 0 {
		// Drop the partial line the window starts in. ReadSlice is bounded by
		// the buffer; a line longer than that is drained in chunks.
		for {
			part, err := reader.ReadSlice('\n')
			if errors.Is(err, bufio.ErrBufferFull) {
				continue
			}
			if err != nil {
				return 0, nil
			}
			_ = part
			break
		}
	}
	count := 0
	for {
		line, readErr := reader.ReadString('\n')
		line = strings.TrimSuffix(line, "\n")
		line = strings.TrimSuffix(line, "\r")
		if line != "" {
			count++
			fn(line)
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return count, nil
			}
			return count, readErr
		}
	}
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
		normalized, err := journalSince(since)
		if err != nil {
			return nil, err
		}
		args = append(args, "--since="+normalized)
	}
	if unit != "" {
		args = append(args, "-u", unit)
	}
	return args, nil
}

var sincePattern = regexp.MustCompile(`^[0-9A-Za-z:+. \-]{1,40}$`)

// journalSince converts RFC3339 (what the panel and the query form use) into
// the "YYYY-MM-DD HH:MM:SS" form journalctl --since accepts. journalctl 252
// rejects a trailing Z outright, so a raw RFC3339 string used to end the SSE
// stream on its first read.
func journalSince(s string) (string, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.Local().Format("2006-01-02 15:04:05"), nil
	}
	if err := validSince(s); err != nil {
		return "", err
	}
	return s, nil
}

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
	var errOut bytes.Buffer
	cmd.Stdout = &limitedWriter{buf: &out, left: journalCap}
	cmd.Stderr = &limitedWriter{buf: &errOut, left: 4 << 10}
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(errOut.String())
		if detail != "" {
			return nil, fmt.Errorf("journalctl: %w: %s", err, detail)
		}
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

// errorLineRe recognises structured levels (logging slog/Zap) and the bracketed
// levels of an nginx error log. It deliberately ignores an empty error= field
// on an INFO line: audit records carry error="" when nothing failed.
var errorLineRe = regexp.MustCompile(`(?i)(\blevel=(error|warn|warning|fatal|critical|panic|emerg|alert)\b|\[(error|warn|warning|crit|critical|alert|emerg)\])`)

// errorLines keeps only lines that carry an error/warning level. logs.errors
// must not turn an all-INFO window into "buckets" of healthy requests.
func errorLines(lines []string) []string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if errorLineRe.MatchString(line) {
			out = append(out, line)
		}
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
		// The regexp only requires a date prefix. A truncated or malformed
		// timestamp must not turn one log line into a panic (and a 500 on the
		// whole query), so keep the line unless it parses as a full timestamp.
		stamp := strings.TrimSpace(ts)
		if len(stamp) < 19 {
			out = append(out, line)
			continue
		}
		if t, err := time.Parse("2006-01-02T15:04:05", stamp[:19]); err == nil && t.Before(cut) {
			continue
		}
		out = append(out, line)
	}
	return out
}
