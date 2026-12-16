package dockerctl

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"saopanel/pkg/protocol"
)

const maxLogBytes = 512 << 10

// Logs fetches stdout+stderr and demultiplexes Docker's 8-byte frame stream.
// The returned text is the newest part of the requested tail, capped at
// 512 KiB: an operator opens the view for the last lines, so dropping the head
// is only useful if the head is what goes. timestamps prefixes every line with
// the daemon's RFC3339Nano clock instead of rendering the text alone.
func (c *Client) Logs(ctx context.Context, id string, tail int, timestamps bool) (protocol.DockerLogs, error) {
	ref, err := NormalizeContainerRef(id)
	if err != nil {
		return protocol.DockerLogs{}, err
	}
	if tail <= 0 {
		tail = 200
	}
	if tail > maxTail {
		tail = maxTail
	}
	q := url.Values{
		"stdout":     {"1"},
		"stderr":     {"1"},
		"tail":       {strconv.Itoa(tail)},
		"timestamps": {boolQuery(timestamps)},
	}
	resp, err := c.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(ref)+"/logs",
		q, nil, protocol.CodeDockerContainerNotFound)
	if err != nil {
		return protocol.DockerLogs{}, err
	}
	decoded, truncated, err := readLogTail(resp, maxLogBytes)
	if err != nil {
		return protocol.DockerLogs{}, err
	}
	if truncated {
		decoded = trimPartialHeadLine(decoded)
	}
	return protocol.DockerLogs{
		Container: ref,
		Logs:      strings.ToValidUTF8(string(decoded), "\uFFFD"),
		Bytes:     len(decoded),
		Truncated: truncated,
	}, nil
}

// readLogTail keeps the last limit bytes of the decoded stream. It detects the
// multiplexed shape from the first frame and decodes as it reads, so neither a
// huge tail nor a single huge frame has to be held in memory twice.
func readLogTail(resp *http.Response, limit int) ([]byte, bool, error) {
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false, httpError(resp.StatusCode, "")
	}
	br := bufio.NewReaderSize(resp.Body, 64<<10)
	head, err := br.Peek(8)
	if err != nil && err != io.EOF && err != bufio.ErrBufferFull {
		return nil, false, responseReadError(resp, err, "读取 Docker 响应失败")
	}
	if len(head) == 8 && dockerFrameHeader(head) {
		return readMuxTail(br, resp, limit)
	}
	return readRawTail(br, resp, limit)
}

func readRawTail(r io.Reader, resp *http.Response, limit int) ([]byte, bool, error) {
	tail := rollingTail{limit: limit}
	if _, err := io.Copy(&tail, r); err != nil {
		return nil, false, responseReadError(resp, err, "读取 Docker 响应失败")
	}
	return tail.Bytes(), tail.truncated, nil
}

// readMuxTail walks the frame headers and appends only payload bytes to the
// rolling tail. A malformed frame ends the walk: a truncated frame cannot be
// decoded, and guessing would splice two streams together.
func readMuxTail(r *bufio.Reader, resp *http.Response, limit int) ([]byte, bool, error) {
	tail := rollingTail{limit: limit}
	header := make([]byte, 8)
	for {
		if _, err := io.ReadFull(r, header); err != nil {
			if err == io.EOF {
				return tail.Bytes(), tail.truncated, nil
			}
			if err == io.ErrUnexpectedEOF {
				return tail.Bytes(), tail.truncated, nil
			}
			return nil, false, responseReadError(resp, err, "读取 Docker 响应失败")
		}
		if !dockerFrameHeader(header) {
			// The stream stopped looking multiplexed. Treat the rest as raw so
			// the answer still shows something instead of silently stopping.
			if _, err := tail.Write(header); err != nil {
				return nil, false, err
			}
			return readRawTailInto(r, resp, &tail)
		}
		size := int64(binary.BigEndian.Uint32(header[4:8]))
		if size == 0 {
			continue
		}
		if _, err := io.CopyN(&tail, r, size); err != nil {
			if err == io.EOF {
				return tail.Bytes(), tail.truncated, nil
			}
			return nil, false, responseReadError(resp, err, "读取 Docker 响应失败")
		}
	}
}

func readRawTailInto(r io.Reader, resp *http.Response, tail *rollingTail) ([]byte, bool, error) {
	if _, err := io.Copy(tail, r); err != nil {
		return nil, false, responseReadError(resp, err, "读取 Docker 响应失败")
	}
	return tail.Bytes(), tail.truncated, nil
}

// rollingTail keeps the newest bytes. The boolean records that a head was
// dropped, which becomes the response's truncated flag.
type rollingTail struct {
	buf       []byte
	limit     int
	truncated bool
}

func (t *rollingTail) Write(p []byte) (int, error) {
	if t.limit <= 0 || len(p) == 0 {
		return len(p), nil
	}
	if len(p) >= t.limit {
		t.buf = append(t.buf[:0], p[len(p)-t.limit:]...)
		t.truncated = true
		return len(p), nil
	}
	if over := len(t.buf) + len(p) - t.limit; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
		t.truncated = true
	}
	t.buf = append(t.buf, p...)
	return len(p), nil
}

func (t *rollingTail) Bytes() []byte { return t.buf }

// trimPartialHeadLine drops the fragment before the first newline after a
// head cut, so the view does not start with half a log line.
func trimPartialHeadLine(buf []byte) []byte {
	if idx := bytes.IndexByte(buf, '\n'); idx >= 0 && idx+1 < len(buf) {
		return buf[idx+1:]
	}
	return buf
}

// demuxDockerLogs recognizes Docker's multiplexed stream:
// [stream(1), 0,0,0, size(4 big-endian)] payload.
func demuxDockerLogs(raw []byte) []byte {
	if len(raw) < 8 || !validDockerFrameHeader(raw) {
		return raw
	}
	out := make([]byte, 0, len(raw))
	for len(raw) >= 8 {
		if !validDockerFrameHeader(raw) {
			return out
		}
		size := int(binary.BigEndian.Uint32(raw[4:8]))
		if size > len(raw)-8 {
			break
		}
		if size > 0 {
			out = append(out, raw[8:8+size]...)
		}
		raw = raw[8+size:]
	}
	return out
}

func dockerFrameHeader(raw []byte) bool {
	if len(raw) < 8 || raw[1] != 0 || raw[2] != 0 || raw[3] != 0 {
		return false
	}
	if raw[0] != 1 && raw[0] != 2 {
		return false
	}
	// A single write can be large, but an absurd length is a corrupt stream,
	// not a frame this reader should try to copy.
	size := binary.BigEndian.Uint32(raw[4:8])
	return size <= 64<<20
}

func validDockerFrameHeader(raw []byte) bool {
	if !dockerFrameHeader(raw) {
		return false
	}
	size := binary.BigEndian.Uint32(raw[4:8])
	return int64(size) <= int64(len(raw)-8)
}

// boolQuery renders the daemon's 1/0 boolean query form.
func boolQuery(v bool) string {
	if v {
		return "1"
	}
	return "0"
}
