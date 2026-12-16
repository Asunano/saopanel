package profile

import (
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
)

// Apply installs the profile into the running process: GOGC, GOMEMLIMIT and
// an optional GOMAXPROCS cap. Environment always wins, so an operator can
// override a unit file without rebuilding. Both spellings are accepted:
// GOGC/GOMEMLIMIT (understood by the runtime itself) and SAOPANEL_GOGC /
// SAOPANEL_GOMEMLIMIT (the names 06 §3.6 writes into the unit).
//
// A malformed value is an error, not a silent default: a typo in a systemd
// unit must not leave the panel running with a 10× budget.
func (p Profile) Apply() error {
	if raw, ok := firstEnv("SAOPANEL_GOGC", "GOGC"); ok {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return fmt.Errorf("GOGC=%q: want a positive integer", raw)
		}
		debug.SetGCPercent(n)
	} else {
		debug.SetGCPercent(p.GOGC)
	}

	if raw, ok := firstEnv("SAOPANEL_GOMEMLIMIT", "GOMEMLIMIT"); ok {
		n, err := ParseBytes(raw)
		if err != nil {
			return fmt.Errorf("GOMEMLIMIT=%q: %w", raw, err)
		}
		debug.SetMemoryLimit(n)
	} else {
		debug.SetMemoryLimit(p.MemLimit)
	}

	if os.Getenv("GOMAXPROCS") == "" {
		if p.MaxProcs > 0 {
			if runtime.GOMAXPROCS(0) > p.MaxProcs {
				runtime.GOMAXPROCS(p.MaxProcs)
			}
		} else if n := runtime.NumCPU(); runtime.GOMAXPROCS(0) != n {
			runtime.GOMAXPROCS(n)
		}
	}
	return nil
}

func firstEnv(names ...string) (string, bool) {
	for _, name := range names {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			return v, true
		}
	}
	return "", false
}

// ParseBytes accepts the forms the runtime accepts (B, KiB, MiB, GiB, KB, MB,
// GB) plus a bare byte count. Go's GOMEMLIMIT parser is stricter about case, so
// the unit files use the canonical "48MiB".
func ParseBytes(raw string) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("empty size")
	}
	mult := int64(1)
	upper := strings.ToUpper(s)
	for _, suffix := range []struct {
		s string
		m int64
	}{
		{"GIB", 1 << 30}, {"MIB", 1 << 20}, {"KIB", 1 << 10},
		{"GB", 1 << 30}, {"MB", 1 << 20}, {"KB", 1 << 10},
		{"G", 1 << 30}, {"M", 1 << 20}, {"K", 1 << 10},
		{"B", 1},
	} {
		if strings.HasSuffix(upper, suffix.s) {
			mult = suffix.m
			s = strings.TrimSpace(s[:len(s)-len(suffix.s)])
			break
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("want a positive size such as 48MiB")
	}
	return n * mult, nil
}
