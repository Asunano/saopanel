package agentcore

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fixtureProc writes a minimal /proc tree so the collector is tested against
// known numbers instead of the machine the test runs on.
func fixtureProc(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"cpuinfo": "processor\t: 0\nmodel name\t: Test CPU\ncpu MHz\t\t: 2400.000\n" +
			"processor\t: 1\nmodel name\t: Test CPU\ncpu MHz\t\t: 2600.000\n",
		"meminfo": "MemTotal:        1000000 kB\nMemFree:          100000 kB\nMemAvailable:     400000 kB\n",
		"loadavg": "0.50 0.40 0.30 2/123 4567\n",
		"uptime":  "12345.67 999.00\n",
		"stat":    "cpu  100 0 50 850 0 0 0 0 0 0\ncpu0 50 0 25 425 0 0 0 0 0 0\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestCollectorSnapshotFromProc(t *testing.T) {
	c := NewCollector(fixtureProc(t))
	snap := c.Snapshot()

	if snap.CPU.Cores != 2 || snap.CPU.Model != "Test CPU" {
		t.Fatalf("cpu = %+v, want 2 cores of Test CPU", snap.CPU)
	}
	if snap.CPU.MHz != 2500 {
		t.Fatalf("mhz = %v, want average 2500", snap.CPU.MHz)
	}
	// The first read only anchors the window: there is no delta yet, so the
	// collector must say so instead of inventing a number.
	if !snap.CPU.WarmingUp || snap.CPU.UsagePct != 0 {
		t.Fatalf("first sample = %+v, want warming_up with no percentage", snap.CPU)
	}
	if snap.Mem.TotalKB != 1000000 || snap.Mem.AvailableKB != 400000 || snap.Mem.UsedKB != 600000 {
		t.Fatalf("mem = %+v", snap.Mem)
	}
	if snap.Mem.UsedPct != 60 {
		t.Fatalf("mem pct = %v, want 60", snap.Mem.UsedPct)
	}
	if snap.Load.One != 0.5 || snap.Load.Procs != 2 {
		t.Fatalf("load = %+v", snap.Load)
	}
	if snap.UptimeSec != 12345 {
		t.Fatalf("uptime = %d, want 12345", snap.UptimeSec)
	}
}

func TestCollectorCPUWindow(t *testing.T) {
	dir := fixtureProc(t)
	c := NewCollector(dir)
	base := time.Unix(1_700_000_000, 0)
	c.now = func() time.Time { return base }

	if got := c.Snapshot().CPU; !got.WarmingUp {
		t.Fatalf("first sample must be warming_up, got %+v", got)
	}

	// 2s later: still inside the 5s window. The anchor must not move.
	c.now = func() time.Time { return base.Add(2 * time.Second) }
	if err := os.WriteFile(filepath.Join(dir, "stat"), []byte("cpu  400 0 250 1350 0 0 0 0 0 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := c.Snapshot().CPU; !got.WarmingUp || got.UsagePct != 0 {
		t.Fatalf("2s sample must stay warming_up, got %+v", got)
	}

	// 6s after the anchor: busy 150→650, total 1000→2000.
	c.now = func() time.Time { return base.Add(6 * time.Second) }
	got := c.Snapshot().CPU
	if got.WarmingUp {
		t.Fatalf("6s sample must be measured, got %+v", got)
	}
	// delta busy = 500, delta total = 1000 → 50%.
	if got.UsagePct != 50 {
		t.Fatalf("usage = %v, want 50", got.UsagePct)
	}
}

func TestCollectorMissingProcDegrades(t *testing.T) {
	c := NewCollector(filepath.Join(t.TempDir(), "does-not-exist"))
	snap := c.Snapshot()
	if snap.CPU.Cores != 0 || snap.Mem.TotalKB != 0 {
		t.Fatalf("missing /proc must degrade to zero values, got %+v / %+v", snap.CPU, snap.Mem)
	}
}

func TestMemGuardReleasesOnlyOverBudget(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	var rss int64 = 3 << 20
	g := newMemGuard(false)
	g.now = func() time.Time { return now }
	g.rss = func() int64 { return rss }
	g.lastActive = now

	if released, _ := g.afterHeartbeat(); released {
		t.Fatal("under budget: no release expected")
	}

	rss = 9 << 20
	if released, _ := g.afterHeartbeat(); !released {
		t.Fatal("over budget: release expected")
	}

	// Immediately after a release the guard is silent even if still over.
	now = now.Add(time.Minute)
	if released, _ := g.afterHeartbeat(); released {
		t.Fatal("second release inside the 5min gap")
	}

	now = now.Add(5 * time.Minute)
	if released, _ := g.afterHeartbeat(); !released {
		t.Fatal("after the gap a new release is allowed")
	}

	// Tiny profile: idle release even under budget, after 10 minutes without
	// a tool call.
	rss = 2 << 20
	tiny := newMemGuard(true)
	tiny.now = func() time.Time { return now }
	tiny.rss = func() int64 { return rss }
	tiny.lastActive = now
	if released, _ := tiny.afterHeartbeat(); released {
		t.Fatal("tiny: fresh activity must not trigger a release")
	}
	now = now.Add(11 * time.Minute)
	if released, _ := tiny.afterHeartbeat(); !released {
		t.Fatal("tiny: idle >10min must release the heap")
	}
}
