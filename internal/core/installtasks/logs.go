package installtasks

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	logTailBytes = 1 << 20
	logTailLines = 2000
)

// AppendLog adds one line to a task's log. The installer owns the log while a
// run is live; this method exists for panel-side reconciliation notes.
func (s *Store) AppendLog(id, level, line string) error {
	if !ValidID(id) {
		return ErrNotFound
	}
	if _, err := s.Get(id); err != nil {
		return err
	}
	if level == "" {
		level = "info"
	}
	f, err := os.OpenFile(filepath.Join(s.root, id+".log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = fmt.Fprintf(f, "%s %s %s\n", nowStamp(), level, line)
	return err
}

// Logs returns the retained tail of a task's log. A task with no log yet is an
// empty page, not an error; an unknown task is ErrNotFound.
func (s *Store) Logs(id string, limit int) (Logs, error) {
	if !ValidID(id) {
		return Logs{}, ErrNotFound
	}
	if _, err := s.Get(id); err != nil {
		return Logs{}, err
	}
	if limit <= 0 || limit > logTailLines {
		limit = logTailLines
	}
	raw, err := os.ReadFile(filepath.Join(s.root, id+".log"))
	if errors.Is(err, os.ErrNotExist) {
		return Logs{Items: []LogLine{}}, nil
	}
	if err != nil {
		return Logs{}, err
	}
	if len(raw) > logTailBytes {
		raw = raw[len(raw)-logTailBytes:]
		if i := strings.IndexByte(string(raw), '\n'); i >= 0 {
			raw = raw[i+1:]
		}
	}
	lines := splitLines(raw)
	truncated := false
	if len(lines) > limit {
		lines = lines[len(lines)-limit:]
		truncated = true
	}
	items := make([]LogLine, 0, len(lines))
	for i, line := range lines {
		items = append(items, parseLine(int64(i+1), line))
	}
	out := Logs{Items: items, Truncated: truncated}
	if len(items) > 0 {
		out.FirstSeq = items[0].Seq
		out.NextSeq = items[len(items)-1].Seq
	}
	return out, nil
}

func splitLines(raw []byte) []string {
	var lines []string
	scanner := bufio.NewScanner(strings.NewReader(string(raw)))
	scanner.Buffer(make([]byte, 0, 64*1024), 256*1024)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	return lines
}

// parseLine understands the installer's "<ts> <level> <text>" prefix and
// treats raw command output lines as info lines.
func parseLine(seq int64, line string) LogLine {
	parts := strings.SplitN(line, " ", 3)
	if len(parts) == 3 && looksLikeStamp(parts[0]) && validLevel(parts[1]) {
		return LogLine{Seq: seq, TS: parts[0], Level: parts[1], Stream: "stdout", Line: parts[2]}
	}
	return LogLine{Seq: seq, Level: "info", Stream: "stdout", Line: line}
}

func looksLikeStamp(s string) bool {
	return len(s) >= 10 && s[4] == '-' && s[7] == '-' && strings.Contains(s, "T")
}

func validLevel(s string) bool {
	switch s {
	case "debug", "info", "warn", "error":
		return true
	default:
		return false
	}
}
