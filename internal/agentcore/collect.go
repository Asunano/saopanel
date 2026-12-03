// Package agentcore is the agent side of the link: dial out to the control
// plane, authenticate with the node token, keep the heartbeat, answer tool
// calls and collect host metrics by reading /proc.
//
// Two rules shape this package:
//   - the token travels in the Authorization header, never in the URL, so it
//     cannot leak into proxy logs or shell history;
//   - metrics come from /proc and statfs, never from an exec'd binary — the
//     agent has no reason to fork and every fork is a liability.
//
// The only contract shared with the panel is pkg/protocol; agentcore and api
// never import each other.
package agentcore

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"saopanel/pkg/protocol"
)

// defaultProcRoot is where Linux exposes the kernel counters.
const defaultProcRoot = "/proc"

// cpuWindow is the shortest interval between two /proc/stat reads that yields a
// usable usage percentage. Shorter windows quantise to whole jiffies and bounce
// between 0% and 100% on a 1C box, so the collector reports warming_up instead.
const cpuWindow = 5 * time.Second

// Collector turns /proc into a protocol.Snapshot. It keeps the previous CPU
// tick sample because /proc/stat only publishes monotonic totals: a usage
// percentage needs a delta.
type Collector struct {
	proc string
	now  func() time.Time

	mu     sync.Mutex
	prev   cpuTicks
	prevAt time.Time
	hasPre bool
	net    netState
	diskIO diskIOState

	staticOnce sync.Once
	static     cpuStatic
	svc        servicesCache
}

type cpuTicks struct{ busy, total uint64 }

type cpuStatic struct {
	model string
	cores int
	mhz   float64
}

// NewCollector returns a collector reading procRoot ("" means /proc).
func NewCollector(procRoot string) *Collector {
	if procRoot == "" {
		procRoot = defaultProcRoot
	}
	return &Collector{proc: procRoot, now: time.Now}
}

// Snapshot reads the host state. Missing files degrade to zero values instead
// of failing the whole snapshot: a container without /proc/cpuinfo should still
// report memory and load.
func (c *Collector) Snapshot() protocol.Snapshot {
	snap := protocol.Snapshot{TakenAt: c.now().Unix()}
	snap.Hostname, _ = os.Hostname()
	snap.UptimeSec = c.uptime()
	snap.CPU = c.cpu()
	snap.Mem = c.mem()
	snap.Load = c.load()
	snap.Disk = diskUsage("/")
	snap.Disk.IO = c.diskStats()
	snap.Net = c.netUsage()
	snap.Services = c.services()
	return snap
}

func (c *Collector) cpu() protocol.CPU {
	st := c.cpuStaticInfo()
	out := protocol.CPU{Model: st.model, Cores: st.cores, MHz: st.mhz}

	ticks, ok := c.statTicks()
	if !ok {
		return out
	}

	now := c.now()
	c.mu.Lock()
	prev, had, prevAt := c.prev, c.hasPre, c.prevAt
	if !had {
		// Anchor the window; there is no delta to report yet.
		c.prev, c.prevAt, c.hasPre = ticks, now, true
		c.mu.Unlock()
		out.WarmingUp = true
		return out
	}
	if now.Sub(prevAt) < cpuWindow || ticks.total <= prev.total {
		// Too short to be meaningful (a dashboard refresh right after the
		// handshake, for example). Do not move the anchor: the next sample
		// keeps measuring from the previous good one, so the window keeps
		// growing instead of restarting every second.
		c.mu.Unlock()
		out.WarmingUp = true
		return out
	}
	c.prev, c.prevAt = ticks, now
	c.mu.Unlock()

	dTotal := ticks.total - prev.total
	dBusy := ticks.busy - prev.busy
	if dBusy > dTotal {
		dBusy = dTotal
	}
	out.UsagePct = round1(100 * float64(dBusy) / float64(dTotal))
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

func (c *Collector) mem() protocol.Mem {
	mi := c.meminfo()
	out := protocol.Mem{TotalKB: mi.total, AvailableKB: mi.available}
	if out.AvailableKB == 0 {
		// Pre-3.14 kernels have no MemAvailable; MemFree is the best proxy.
		out.AvailableKB = mi.free
	}
	if out.TotalKB > 0 {
		if out.AvailableKB > out.TotalKB {
			out.AvailableKB = out.TotalKB
		}
		out.UsedKB = out.TotalKB - out.AvailableKB
		out.UsedPct = round1(100 * float64(out.UsedKB) / float64(out.TotalKB))
	}
	return out
}

// meminfo holds the three values the snapshot needs. Parsing only those keeps
// the per-sample allocation at a few hundred bytes.
type meminfo struct{ total, available, free uint64 }

func (c *Collector) meminfo() meminfo {
	var out meminfo
	f, err := os.Open(filepath.Join(c.proc, "meminfo"))
	if err != nil {
		return out
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		key, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		var dst *uint64
		switch key {
		case "MemTotal":
			dst = &out.total
		case "MemAvailable":
			dst = &out.available
		case "MemFree":
			dst = &out.free
		default:
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		if v, err := strconv.ParseUint(fields[0], 10, 64); err == nil {
			*dst = v
		}
	}
	return out
}

// servicesCache is refreshed at most once a minute: unit files change when an
// operator installs something, not every heartbeat.
type servicesCache struct {
	at  time.Time
	val protocol.Services
}

// services counts enabled systemd units by listing directories. No fork, no
// systemctl, no D-Bus: the agent must stay useful on a box where the panel is
// the only thing running.
func (c *Collector) services() protocol.Services {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now()
	if !c.svc.at.IsZero() && now.Sub(c.svc.at) < time.Minute {
		return c.svc.val
	}
	seen, systemd := countUnits()
	c.svc = servicesCache{at: now, val: protocol.Services{Enabled: len(seen), Systemd: systemd}}
	return c.svc.val
}

// countUnits reads both the runtime and the persistent unit directories and
// merges their names. A missing directory simply contributes nothing.
func countUnits() (map[string]struct{}, bool) {
	seen := make(map[string]struct{}, 32)
	systemd := false
	for _, root := range []string{"/run/systemd/system", "/etc/systemd/system"} {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		systemd = true
		collectUnits(seen, root, entries)
	}
	return seen, systemd
}

func collectUnits(seen map[string]struct{}, root string, entries []os.DirEntry) {
	for _, e := range entries {
		name := e.Name()
		switch {
		case strings.HasSuffix(name, ".service"):
			seen[name] = struct{}{}
		case e.IsDir() && strings.HasSuffix(name, ".wants"):
			collectWants(seen, filepath.Join(root, name))
		}
	}
}

func collectWants(seen map[string]struct{}, dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".service") {
			seen[e.Name()] = struct{}{}
		}
	}
}

func (c *Collector) load() protocol.Load {
	raw, err := os.ReadFile(filepath.Join(c.proc, "loadavg"))
	if err != nil {
		return protocol.Load{}
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 3 {
		return protocol.Load{}
	}
	out := protocol.Load{}
	out.One, _ = strconv.ParseFloat(fields[0], 64)
	out.Five, _ = strconv.ParseFloat(fields[1], 64)
	out.Fifteen, _ = strconv.ParseFloat(fields[2], 64)
	if len(fields) > 3 {
		// "1/841": the numerator is the runnable entity count.
		if runnable, _, ok := strings.Cut(fields[3], "/"); ok {
			out.Procs, _ = strconv.Atoi(runnable)
		}
	}
	return out
}

func (c *Collector) uptime() int64 {
	raw, err := os.ReadFile(filepath.Join(c.proc, "uptime"))
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return 0
	}
	sec, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0
	}
	return int64(sec)
}

// diskUsage is statfs, not df: no fork, no parsing.
func diskUsage(path string) protocol.Disk {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return protocol.Disk{}
	}
	bs := uint64(st.Bsize)
	total := st.Blocks * bs / 1024
	free := st.Bavail * bs / 1024
	if total == 0 {
		return protocol.Disk{}
	}
	used := total - free
	return protocol.Disk{
		TotalKB: total,
		UsedKB:  used,
		UsedPct: round1(100 * float64(used) / float64(total)),
	}
}

func round1(v float64) float64 {
	return float64(int64(v*10+0.5)) / 10
}
