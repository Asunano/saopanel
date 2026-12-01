package agentcore

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"saopanel/pkg/protocol"
)

type netCounters struct {
	rx uint64
	tx uint64
}

type netState struct {
	prev netCounters
	at   time.Time
	has  bool
}

// netUsage reads /proc/net/dev (no fork) and derives bytes/second from the
// previous sample. Loopback is excluded so a busy panel does not dominate the
// host's network graph.
func (c *Collector) netUsage() protocol.Net {
	total, ok := readNetDev(filepath.Join(c.proc, "net", "dev"))
	if !ok {
		return protocol.Net{}
	}
	now := c.now()
	out := protocol.Net{RXBytes: total.rx, TXBytes: total.tx}

	c.mu.Lock()
	prev, had, at := c.net, c.net.has, c.net.at
	if had && now.After(at) && total.rx >= prev.prev.rx && total.tx >= prev.prev.tx {
		secs := now.Sub(at).Seconds()
		if secs > 0 {
			out.RXBps = float64(total.rx-prev.prev.rx) / secs
			out.TXBps = float64(total.tx-prev.prev.tx) / secs
		}
	}
	c.net = netState{prev: total, at: now, has: true}
	c.mu.Unlock()
	return out
}

func readNetDev(path string) (netCounters, bool) {
	f, err := os.Open(path)
	if err != nil {
		return netCounters{}, false
	}
	defer f.Close()

	var out netCounters
	sc := bufio.NewScanner(f)
	first := true
	for sc.Scan() {
		line := sc.Text()
		if first {
			first = false
			continue
		}
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "" || name == "lo" {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) < 9 {
			continue
		}
		rx, errRX := strconv.ParseUint(fields[0], 10, 64)
		tx, errTX := strconv.ParseUint(fields[8], 10, 64)
		if errRX != nil || errTX != nil {
			continue
		}
		out.rx += rx
		out.tx += tx
	}
	return out, true
}
