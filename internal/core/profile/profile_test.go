package profile

import (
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
