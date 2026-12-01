package dockerctl

import (
	"context"
	"encoding/binary"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"saopanel/pkg/protocol"
)

const maxLogBytes = 512 << 10

// Logs fetches stdout+stderr and demultiplexes Docker's 8-byte frame stream.
// The returned text is capped at 512 KiB.
func (c *Client) Logs(ctx context.Context, id string, tail int) (protocol.DockerLogs, error) {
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
		"timestamps": {"0"},
	}
	resp, err := c.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(ref)+"/logs",
		q, nil, protocol.CodeDockerContainerNotFound)
	if err != nil {
		return protocol.DockerLogs{}, err
	}
	raw, truncated, err := readCapped(resp, maxLogBytes)
	if err != nil {
		return protocol.DockerLogs{}, err
	}
	decoded := demuxDockerLogs(raw)
	if len(decoded) > maxLogBytes {
		decoded = decoded[:maxLogBytes]
		truncated = true
	}
	return protocol.DockerLogs{
		Container: ref,
		Logs:      strings.ToValidUTF8(string(decoded), "\uFFFD"),
		Bytes:     len(decoded),
		Truncated: truncated,
	}, nil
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

func validDockerFrameHeader(raw []byte) bool {
	if len(raw) < 8 || raw[1] != 0 || raw[2] != 0 || raw[3] != 0 {
		return false
	}
	if raw[0] != 1 && raw[0] != 2 {
		return false
	}
	size := binary.BigEndian.Uint32(raw[4:8])
	return int64(size) <= int64(len(raw)-8)
}
