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

// primedCollector wires a collector to a fake clock. The startup prime's sleep
// advances that clock and writes primeStat, so the first Snapshot measures a
// real delta without spending 500ms of wall time.
func primedCollector(t *testing.T, dir, primeStat string, base time.Time) (*Collector, *time.Time) {
	t.Helper()
	c := NewCollector(dir)
	now := base
	c.now = func() time.Time { return now }
	c.sleep = func(d time.Duration) {
		now = now.Add(d)
		if primeStat == "" {
			return
		}
		if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(primeStat), 0o644); err != nil {
			t.Fatalf("write stat during prime: %v", err)
		}
	}
	return c, &now
}

// primeStatAfterBusy is /proc/stat after the 500ms startup prime: busy
// 150→600, total 1000→2000, so the first reading is 45%.
const primeStatAfterBusy = "cpu  300 0 300 1400 0 0 0 0 0 0\n"

func TestCollectorFirstSnapshotFromStartupPrime(t *testing.T) {
	base := time.Unix(1_700_000_000, 0)
	c, _ := primedCollector(t, fixtureProc(t), primeStatAfterBusy, base)
	snap := c.Snapshot()

	if snap.CPU.Cores != 2 || snap.CPU.Model != "Test CPU" {
		t.Fatalf("cpu = %+v, want 2 cores of Test CPU", snap.CPU)
	}
	if snap.CPU.MHz != 2500 {
		t.Fatalf("mhz = %v, want average 2500", snap.CPU.MHz)
	}
	// The very first snapshot is usable: the startup prime measured 500ms of
	// ticks, so the dashboard does not have to wait for a heartbeat. It is
	// flagged Estimated because that window is shorter than cpuWindow.
	if snap.CPU.WarmingUp || snap.CPU.UsagePct != 45 {
		t.Fatalf("first sample = %+v, want 45%% from the startup prime", snap.CPU)
	}
	if !snap.CPU.Estimated {
		t.Fatalf("first sample = %+v, want estimated (short prime window)", snap.CPU)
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

func TestCollectorShortWindowReusesLastValid(t *testing.T) {
	dir := fixtureProc(t)
	base := time.Unix(1_700_000_000, 0)
	// After the prime: busy 225, total 1500 (15% over the 500ms window).
	c, now := primedCollector(t, dir, "cpu  150 0 75 1275 0 0 0 0 0 0\n", base)

	if got := c.Snapshot().CPU; got.WarmingUp || got.UsagePct != 15 || !got.Estimated {
		t.Fatalf("first sample = %+v, want estimated 15%%", got)
	}

	// 2s later (1.5s after the prime anchor): still inside cpuWindow. The
	// collector must reuse the last valid value, flagged, instead of flipping
	// back to warming_up. The anchor must not move.
	*now = base.Add(2 * time.Second)
	if err := os.WriteFile(filepath.Join(dir, "stat"), []byte("cpu  400 0 250 1350 0 0 0 0 0 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := c.Snapshot().CPU
	if got.WarmingUp || !got.Estimated || got.UsagePct != 15 {
		t.Fatalf("2s sample = %+v, want estimated 15%% (last valid)", got)
	}

	// 5s after the prime anchor: a full window. busy 225→650, total 1500→2000.
	*now = base.Add(primeWindow + cpuWindow)
	got = c.Snapshot().CPU
	if got.WarmingUp || got.Estimated {
		t.Fatalf("full-window sample = %+v, want a current measurement", got)
	}
	if got.UsagePct != 85 {
		t.Fatalf("usage = %v, want 85", got.UsagePct)
	}

	// 1s later: keep the last measured 85% as an estimate, not a new 50%.
	*now = base.Add(primeWindow + cpuWindow + time.Second)
	if err := os.WriteFile(filepath.Join(dir, "stat"), []byte("cpu  450 0 250 1400 0 0 0 0 0 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got = c.Snapshot().CPU
	if got.WarmingUp || !got.Estimated || got.UsagePct != 85 {
		t.Fatalf("1s sample = %+v, want estimated 85%%", got)
	}

	// 5s after that anchor: the collector measures again (busy 650→750,
	// total 2000→2200, 50%).
	*now = base.Add(primeWindow + 2*cpuWindow + time.Second)
	if err := os.WriteFile(filepath.Join(dir, "stat"), []byte("cpu  500 0 250 1450 0 0 0 0 0 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got = c.Snapshot().CPU
	if got.WarmingUp || got.Estimated || got.UsagePct != 50 {
		t.Fatalf("next full-window sample = %+v, want current 50%%", got)
	}
}

func TestCollectorMissingProcDegrades(t *testing.T) {
	c := NewCollector(filepath.Join(t.TempDir(), "does-not-exist"))
	snap := c.Snapshot()
	if snap.CPU.Cores != 0 || snap.Mem.TotalKB != 0 {
		t.Fatalf("missing /proc must degrade to zero values, got %+v / %+v", snap.CPU, snap.Mem)
	}
	// Nothing can be measured: the flag must stay honest rather than invent 0%.
	if !snap.CPU.WarmingUp || snap.CPU.Estimated || snap.CPU.UsagePct != 0 {
		t.Fatalf("missing /proc cpu = %+v, want warming_up", snap.CPU)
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

func TestMemGuardSetTinySwitchesIdleRule(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	g := newMemGuard(false)
	g.now = func() time.Time { return now }
	g.rss = func() int64 { return 1 << 20 }
	g.lastActive = now

	g.setTiny(true)
	if !g.isTiny() {
		t.Fatal("setTiny(true) did not enable the idle rule")
	}
	now = now.Add(11 * time.Minute)
	if released, _ := g.afterHeartbeat(); !released {
		t.Fatal("tiny idle rule must release after 10 minutes without activity")
	}

	g.setTiny(false)
	if g.isTiny() {
		t.Fatal("setTiny(false) did not disable the idle rule")
	}
	now = now.Add(6 * time.Minute)
	if released, _ := g.afterHeartbeat(); released {
		t.Fatal("standard profile must not release on idle under budget")
	}
}
