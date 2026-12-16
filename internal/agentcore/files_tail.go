package agentcore

// Bounded tails shared by the log endpoints. This started as a minimal copy of
// the panel log module's tailFile; P7-3 deleted that module, so the reader lives
// only here. The agent still must not import a panel module (lint-arch rule
// 5/7). Nothing here reads a whole file.

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
)

const (
	logTailDefaultLines = 200
	logTailMaxLines     = 2000
	logTailChunk        = 32 << 10

	// logStreamChunk bounds one incremental read. It is also the log-text
	// budget of one SSE frame: a poll and a frame then share one bound, so a
	// burst cannot turn into an unbounded write.
	logStreamChunk = 32 << 10
)

// tailFile returns the last n lines and the file size they end at. It walks
// backwards in 32 KiB chunks, so a large log costs O(n) memory, not O(file).
func tailFile(f *os.File, n int) ([]string, int64, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	size := info.Size()
	if n <= 0 || n > logTailMaxLines {
		n = logTailDefaultLines
	}
	var buf []byte
	pos := size
	newlines := 0
	for pos > 0 && newlines <= n {
		step := int64(logTailChunk)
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
	lines := splitTailLines(string(buf))
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines, size, nil
}

func splitTailLines(s string) []string {
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// readFrom returns the lines appended after offset and the offset to pass next
// time.
//
// It is the incremental half of tailFile for the SSE tail: one call reads at
// most logStreamChunk bytes, so a writer that appends faster than the poll can
// never make the handler allocate the whole file. Only complete lines are
// consumed; a line that is still being written is left for the next poll rather
// than sent twice, and next therefore always describes a byte the client has
// fully seen.
//
// A single line longer than the read window is the one exception: the window is
// returned as one (truncated at the frame bound by the caller) line so the
// offset still advances instead of stalling the stream on the same bytes.
func readFrom(f *os.File, offset int64) (lines []string, next int64, err error) {
	info, err := f.Stat()
	if err != nil {
		return nil, offset, err
	}
	size := info.Size()
	if offset < 0 {
		offset = 0
	}
	if offset >= size {
		return nil, offset, nil
	}
	n := size - offset
	if n > logStreamChunk {
		n = logStreamChunk
	}
	buf := make([]byte, n)
	read, err := f.ReadAt(buf, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, offset, err
	}
	buf = buf[:read]
	cut := bytes.LastIndexByte(buf, '\n')
	if cut < 0 {
		if read > 0 && offset+int64(read) < size {
			return []string{string(buf)}, offset + int64(read), nil
		}
		return nil, offset, nil
	}
	return splitTailLines(string(buf[:cut])), offset + int64(cut) + 1, nil
}
