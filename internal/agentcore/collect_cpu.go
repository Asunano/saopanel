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

// cpuWindow is the preferred interval between two /proc/stat reads that yields
// a stable usage percentage. Longer windows average away brief spikes; much
// shorter ones quantise to whole jiffies and bounce between 0% and 100% on a
// 1C box — those are only used once, by the startup prime.
const cpuWindow = 5 * time.Second

// primeWindow is the startup sampling window. The first Snapshot would
// otherwise have no previous /proc/stat read and report warming_up, which the
// dashboard shows as "waiting for a sample" until the next heartbeat. 500ms is
// ~50 jiffies at the common 100Hz clock: coarse, but an honest first reading,
// and it is flagged Estimated until a full cpuWindow has been measured.
const primeWindow = 500 * time.Millisecond

type cpuTicks struct{ busy, total uint64 }

type cpuStatic struct {
	model string
	cores int
	mhz   float64
}

func (c *Collector) cpu() protocol.CPU {
	st := c.cpuStaticInfo()
	out := protocol.CPU{Model: st.model, Cores: st.cores, MHz: st.mhz}

	// The startup prime costs one short wait on the very first sample only, so
	// the first dashboard render and the first inventory GET already carry a
	// number instead of "—".
	c.prime()

	ticks, ok := c.statTicks()
	if !ok {
		// No /proc/stat: there is no percentage to report. Do not let a zero
		// read as "0% busy".
		out.WarmingUp = true
		return out
	}

	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	prev, had, prevAt := c.prev, c.hasPre, c.prevAt

	if !had {
		// The prime could not read /proc/stat (missing or unparsable). Anchor
		// here and tell the truth: there is no delta yet.
		c.prev, c.prevAt, c.hasPre = ticks, now, true
		out.WarmingUp = true
		return out
	}
	if ticks.total <= prev.total {
		// A counter reset (or two reads inside the same jiffy). Re-anchor only
		// when it actually went backwards, and keep the last measured value.
		if ticks.total < prev.total {
			c.prev, c.prevAt = ticks, now
		}
		return c.lastKnown(out)
	}
	if now.Sub(prevAt) < cpuWindow {
		// Too short for a stable full-window measurement. Reuse the last valid
		// percentage instead of resetting the card to "waiting"; the Estimated
		// flag keeps it from being mistaken for a current reading. Do not move
		// the anchor: the next sample keeps measuring from the previous good
		// one, so the window grows instead of restarting every refresh.
		return c.lastKnown(out)
	}

	c.prev, c.prevAt = ticks, now
	out.UsagePct = cpuUsage(prev, ticks)
	c.lastPct, c.lastOK = out.UsagePct, true
	return out
}

// prime establishes a previous /proc/stat sample before the first Snapshot
// needs a delta. It runs once per collector; concurrent first callers wait for
// the same prime instead of each starting a window.
func (c *Collector) prime() {
	c.primeOnce.Do(func() {
		first, ok := c.statTicks()
		if !ok {
			return
		}
		at := c.now()
		c.mu.Lock()
		c.prev, c.prevAt, c.hasPre = first, at, true
		c.mu.Unlock()

		c.sleep(primeWindow)

		second, ok := c.statTicks()
		if !ok {
			return
		}
		at = c.now()
		c.mu.Lock()
		defer c.mu.Unlock()
		c.prev, c.prevAt = second, at
		if second.total > first.total {
			c.lastPct = cpuUsage(first, second)
			c.lastOK = true
		}
	})
}

// cpuUsage is the busy share between two counter reads, clamped so a tick
// bookkeeping race cannot report more than 100%.
func cpuUsage(prev, cur cpuTicks) float64 {
	dTotal := cur.total - prev.total
	dBusy := cur.busy - prev.busy
	if dBusy > dTotal {
		dBusy = dTotal
	}
	return round1(100 * float64(dBusy) / float64(dTotal))
}

// lastKnown returns the previous valid percentage flagged as Estimated. When
// there has never been one, WarmingUp is the only honest answer.
func (c *Collector) lastKnown(out protocol.CPU) protocol.CPU {
	if c.lastOK {
		out.UsagePct = c.lastPct
		out.Estimated = true
		return out
	}
	out.WarmingUp = true
	return out
}

// cpuStaticInfo reads /proc/cpuinfo once: model, core count and clock do not
// change under a running agent often enough to re-read every 10s.
func (c *Collector) cpuStaticInfo() cpuStatic {
	c.staticOnce.Do(func() {
		f, err := os.Open(filepath.Join(c.proc, "cpuinfo"))
		if err != nil {
			c.static.cores = 0
			return
		}
		defer f.Close()

		var st cpuStatic
		var mhzSum float64
		var mhzN int
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := sc.Text()
			key, val, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			key = strings.TrimSpace(key)
			val = strings.TrimSpace(val)
			switch key {
			case "processor":
				st.cores++
			case "model name":
				if st.model == "" {
					st.model = val
				}
			case "cpu MHz":
				if v, err := strconv.ParseFloat(val, 64); err == nil {
					mhzSum += v
					mhzN++
				}
			}
		}
		if mhzN > 0 {
			st.mhz = round1(mhzSum / float64(mhzN))
		}
		c.static = st
	})
	return c.static
}

// statTicks parses the aggregate "cpu" line of /proc/stat.
// Fields: user nice system idle iowait irq softirq steal guest guest_nice.
func (c *Collector) statTicks() (cpuTicks, bool) {
	f, err := os.Open(filepath.Join(c.proc, "stat"))
	if err != nil {
		return cpuTicks{}, false
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		fields := strings.Fields(line)[1:]
		var t cpuTicks
		for i, s := range fields {
			v, err := strconv.ParseUint(s, 10, 64)
			if err != nil {
				return cpuTicks{}, false
			}
			t.total += v
			// iowait (index 4) is not busy time: the CPU is idle waiting.
			if i == 3 || i == 4 {
				continue
			}
			t.busy += v
		}
		return t, t.total > 0
	}
	return cpuTicks{}, false
}
