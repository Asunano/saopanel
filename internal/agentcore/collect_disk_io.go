package agentcore

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"saopanel/pkg/protocol"
)

type diskCounters struct {
	readOps     uint64
	readSectors uint64
	readMs      uint64
	writeOps    uint64
	writeSect   uint64
	writeMs     uint64
}

type diskIOState struct {
	prev map[string]diskCounters
	at   time.Time
	has  bool
}

// whole-disk names only: sda/nvme0n1, not sda1/nvme0n1p1. md/dm are included
// because they are what an operator usually means by "the data disk".
var diskNameRe = regexp.MustCompile(`^(sd[a-z]+|vd[a-z]+|xvd[a-z]+|nvme\d+n\d+|mmcblk\d+|md\d+|dm-\d+)$`)

// diskStats reads /proc/diskstats and returns per-device deltas. It never
// forks; /proc/diskstats is one small read.
func (c *Collector) diskStats() []protocol.DiskIO {
	now := c.now()
	cur, ok := readDiskStats(filepath.Join(c.proc, "diskstats"))
	if !ok {
		return nil
	}
	c.mu.Lock()
	prev, had, at := c.diskIO.prev, c.diskIO.has, c.diskIO.at
	c.mu.Unlock()

	names := make([]string, 0, len(cur))
	for name := range cur {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]protocol.DiskIO, 0, len(names))
	for _, name := range names {
		item := protocol.DiskIO{Name: name}
		if had && now.After(at) {
			if before, exists := prev[name]; exists {
				item = diskDelta(name, cur[name], before, now.Sub(at))
			}
		}
		out = append(out, item)
	}

	c.mu.Lock()
	c.diskIO = diskIOState{prev: cur, at: now, has: true}
	c.mu.Unlock()
	return out
}

// diskDelta is one device's throughput since the previous sample. Returning a
// value instead of mutating inside the loop keeps the nesting budget sane.
func diskDelta(name string, cur, before diskCounters, elapsed time.Duration) protocol.DiskIO {
	item := protocol.DiskIO{Name: name}
	secs := elapsed.Seconds()
	readOps := float64(cur.readOps) - float64(before.readOps)
	writeOps := float64(cur.writeOps) - float64(before.writeOps)
	readSect := float64(cur.readSectors) - float64(before.readSectors)
	writeSect := float64(cur.writeSect) - float64(before.writeSect)
	if secs <= 0 || readOps < 0 || writeOps < 0 || readSect < 0 || writeSect < 0 {
		return item
	}
	item.ReadBps = round1(readSect * 512 / secs)
	item.WriteBps = round1(writeSect * 512 / secs)
	item.ReadIOPS = round1(readOps / secs)
	item.WriteIOPS = round1(writeOps / secs)
	ops := readOps + writeOps
	ms := float64(cur.readMs) - float64(before.readMs) +
		float64(cur.writeMs) - float64(before.writeMs)
	if ops > 0 && ms >= 0 {
		item.AwaitMs = round1(ms / ops)
	}
	return item
}

func readDiskStats(path string) (map[string]diskCounters, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()

	out := make(map[string]diskCounters)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 14 {
			continue
		}
		name := fields[2]
		if !diskNameRe.MatchString(name) {
			continue
		}
		item := diskCounters{}
		item.readOps, _ = strconv.ParseUint(fields[3], 10, 64)
		item.readSectors, _ = strconv.ParseUint(fields[5], 10, 64)
		item.readMs, _ = strconv.ParseUint(fields[6], 10, 64)
		item.writeOps, _ = strconv.ParseUint(fields[7], 10, 64)
		item.writeSect, _ = strconv.ParseUint(fields[9], 10, 64)
		item.writeMs, _ = strconv.ParseUint(fields[10], 10, 64)
		out[name] = item
	}
	return out, true
}
