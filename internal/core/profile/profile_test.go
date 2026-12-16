package profile

import (
	"runtime"
	"runtime/debug"
	"testing"
	"time"
)

func TestTinyIsAlwaysTheSmallerBudget(t *testing.T) {
	p := Panel(true)
	if p.Name != "tiny" || p.GOGC != 25 || p.MemLimit != 48*MiB {
		t.Fatalf("panel tiny = %+v", p)
	}
	if p.SampleEvery != 60*time.Second || p.RingPoints != 720 || p.History {
		t.Fatalf("tiny sampling = %+v, want 60s / 720 / history off", p)
	}
	if a := Agent(true); a.MemLimit != 20*MiB || a.GOGC != 25 {
		t.Fatalf("agent tiny = %+v", a)
	}
	if std := Panel(false); std.SampleEvery != 10*time.Second || !std.History {
		t.Fatalf("panel standard = %+v", std)
	}
}

func TestParseBytes(t *testing.T) {
	cases := map[string]int64{
		"20MiB": 20 << 20,
		"48M":   48 << 20,
		"1GiB":  1 << 30,
		"4096":  4096,
	}
	for in, want := range cases {
		got, err := ParseBytes(in)
		if err != nil || got != want {
			t.Fatalf("ParseBytes(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "0", "abc", "-1MiB"} {
		if _, err := ParseBytes(bad); err == nil {
			t.Fatalf("ParseBytes(%q) must fail", bad)
		}
	}
}

func TestApplyRestoresNumCPUAfterTinyCap(t *testing.T) {
	t.Setenv("GOMAXPROCS", "")
	t.Setenv("GOGC", "")
	t.Setenv("SAOPANEL_GOGC", "")
	t.Setenv("GOMEMLIMIT", "")
	t.Setenv("SAOPANEL_GOMEMLIMIT", "")
	oldProcs := runtime.GOMAXPROCS(0)
	defer runtime.GOMAXPROCS(oldProcs)
	oldGC := debug.SetGCPercent(-1)
	oldMem := debug.SetMemoryLimit(-1)
	defer func() {
		debug.SetGCPercent(oldGC)
		debug.SetMemoryLimit(oldMem)
	}()

	runtime.GOMAXPROCS(4)
	if err := Panel(true).Apply(); err != nil {
		t.Fatalf("apply tiny: %v", err)
	}
	if got := runtime.GOMAXPROCS(0); got != 2 {
		t.Fatalf("tiny GOMAXPROCS = %d, want 2", got)
	}
	if err := Panel(false).Apply(); err != nil {
		t.Fatalf("apply standard: %v", err)
	}
	if got := runtime.GOMAXPROCS(0); got != runtime.NumCPU() {
		t.Fatalf("standard GOMAXPROCS = %d, want NumCPU %d", got, runtime.NumCPU())
	}
}
