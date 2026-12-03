package agentcore

import (
	"bufio"
	"os"
	"path/filepath"
	"sort"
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
	prev map[string]netCounters
	at   time.Time
	has  bool
}

// netUsage reads /proc/net/dev (no fork) and derives bytes/second per NIC from
// the previous sample. Loopback is excluded so a busy panel does not dominate
// the host's network graph. The aggregate fields stay for older clients.
func (c *Collector) netUsage() protocol.Net {
	per, total, ok := readNetDev(filepath.Join(c.proc, "net", "dev"))
	if !ok {
		return protocol.Net{}
	}
	now := c.now()
	out := protocol.Net{RXBytes: total.rx, TXBytes: total.tx}

	c.mu.Lock()
	prev, had, at := c.net.prev, c.net.has, c.net.at
	if had && now.After(at) {
		out.RXBps = rate(total.rx, prev, now, at, true)
		out.TXBps = rate(total.tx, prev, now, at, false)
	}
	names := make([]string, 0, len(per))
	for name := range per {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		cur := per[name]
		item := protocol.NetInterface{Name: name, RXBytes: cur.rx, TXBytes: cur.tx}
		if had && now.After(at) {
			if before, exists := prev[name]; exists {
				item.RXBps = deltaRate(cur.rx, before.rx, now.Sub(at))
				item.TXBps = deltaRate(cur.tx, before.tx, now.Sub(at))
			}
		}
		out.Interfaces = append(out.Interfaces, item)
	}
	c.net = netState{prev: per, at: now, has: true}
	c.mu.Unlock()
	return out
}

func rate(total uint64, prev map[string]netCounters, now, at time.Time, rx bool) float64 {
	var sum uint64
	for _, item := range prev {
		if rx {
			sum += item.rx
		} else {
			sum += item.tx
		}
	}
	return deltaRate(total, sum, now.Sub(at))
}

func deltaRate(cur, prev uint64, elapsed time.Duration) float64 {
	if elapsed <= 0 || cur < prev {
		return 0
	}
	return float64(cur-prev) / elapsed.Seconds()
}

func readNetDev(path string) (map[string]netCounters, netCounters, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, netCounters{}, false
	}
	defer f.Close()

	out := make(map[string]netCounters)
	var total netCounters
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
		out[name] = netCounters{rx: rx, tx: tx}
		total.rx += rx
		total.tx += tx
	}
	return out, total, true
}
