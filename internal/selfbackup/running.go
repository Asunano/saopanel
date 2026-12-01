package selfbackup

// Panel liveness markers. A restore must not replace the live database while
// the control plane still has it open. The PID file catches a running process
// on Unix; the heartbeat catches a frozen process and is the only portable
// signal on Windows.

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
	pidName       = "panel.pid"
	heartbeatName = "panel.heartbeat"
	heartbeatTTL  = 2 * time.Minute
)

// MarkRunning writes the markers and starts the heartbeat. The returned stop
// function cancels the heartbeat and removes both files.
func MarkRunning(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	pidPath := filepath.Join(dir, pidName)
	hbPath := filepath.Join(dir, heartbeatName)
	if err := writeBytes(pidPath, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		return nil, err
	}
	if err := writeBytes(hbPath, []byte(time.Now().UTC().Format(time.RFC3339Nano)), 0o600); err != nil {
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

// Running reports whether a panel is using the state directory.
func Running(dir string) bool {
	if dir == "" {
		return false
	}
	if pid := readPID(filepath.Join(dir, pidName)); pid > 0 && pidAlive(pid) {
		return true
	}
	raw, err := os.ReadFile(filepath.Join(dir, heartbeatName))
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
