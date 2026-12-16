package selfbackup

// Panel liveness markers. A restore must not replace the live database while
// a control-plane process still has it open. The PID file catches a running
// process on Unix; the heartbeat catches a frozen process and is the only
// portable signal on Windows.
//
// With two panels on one state directory a shared panel.pid/panel.heartbeat
// is wrong: the second process overwrites the first, and either shutdown
// removes the file while the other is still running. Each panel therefore
// writes panel-<safe-id>.pid/.heartbeat. Running scans every panel-<id> and
// legacy panel.* marker, so either process can answer for the shared root.

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"saopanel/internal/core/rt"
)

const (
	markerPrefix = "panel"
	pidSuffix    = ".pid"
	hbSuffix     = ".heartbeat"
	heartbeatTTL = 2 * time.Minute
)

// MarkRunning writes this panel's markers and starts the heartbeat. The
// returned stop function cancels the heartbeat and removes only this panel's
// files, never another panel's.
func MarkRunning(dir, panelID string) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	base := markerBase(panelID)
	pidPath := filepath.Join(dir, base+pidSuffix)
	hbPath := filepath.Join(dir, base+hbSuffix)
	if err := writeBytes(pidPath, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		return nil, err
	}
	if err := writeBytes(hbPath, []byte(time.Now().UTC().Format(time.RFC3339Nano)), 0o600); err != nil {
		_ = os.Remove(pidPath)
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	rt.Go("panel.heartbeat", func(context.Context) {
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				_ = writeBytes(hbPath, []byte(time.Now().UTC().Format(time.RFC3339Nano)), 0o600)
			}
		}
	})
	return func() {
		cancel()
		_ = os.Remove(pidPath)
		_ = os.Remove(hbPath)
	}, nil
}

// markerBase maps panel.id to a filename base. panel.id is already validated
// to letters, digits, '.', '-' and '_' at config load; sanitise again so this
// package does not depend on that invariant (and so an empty id still gets a
// distinct marker instead of silently using the legacy shared path).
func markerBase(panelID string) string {
	id := safePanelID(panelID)
	if id == "" {
		return markerPrefix + "-default"
	}
	return markerPrefix + "-" + id
}

func safePanelID(panelID string) string {
	panelID = strings.TrimSpace(panelID)
	var b strings.Builder
	for _, r := range panelID {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

// Running reports whether any panel is using the state directory. It checks
// every panel-<id>.pid/.heartbeat, so one panel stopping cannot clear the
// signal of another. The legacy panel.pid/panel.heartbeat names match too.
func Running(dir string) bool {
	if dir == "" {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			continue
		}
		switch {
		case isMarkerName(name, pidSuffix):
			if pid := readPID(filepath.Join(dir, name)); pid > 0 && pidAlive(pid) {
				return true
			}
		case isMarkerName(name, hbSuffix):
			if heartbeatFresh(filepath.Join(dir, name)) {
				return true
			}
		}
	}
	return false
}

// isMarkerName accepts the legacy panel.pid/panel.heartbeat and the
// panel-aware panel-<id>.pid/panel-<id>.heartbeat, but not an unrelated file
// that merely starts with "panel".
func isMarkerName(name, suffix string) bool {
	if !strings.HasSuffix(name, suffix) {
		return false
	}
	base := strings.TrimSuffix(name, suffix)
	return base == markerPrefix || strings.HasPrefix(base, markerPrefix+"-")
}

func heartbeatFresh(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	ts, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(string(raw)))
	if err != nil {
		return false
	}
	return time.Since(ts) < heartbeatTTL
}

func readPID(path string) int {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}
