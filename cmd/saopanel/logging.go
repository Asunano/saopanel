package main

import (
	"context"
	"log/slog"
	"os"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"time"
)

func newLogger(level string) *slog.Logger {
	var lv slog.Level
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		lv = slog.LevelDebug
	case "warn":
		lv = slog.LevelWarn
	case "error":
		lv = slog.LevelError
	default:
		lv = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lv}))
}

// idleRelease hands the heap back after ten minutes without a real request
// (01 §1.2 row 9, Tiny only). It is deliberately not a periodic forced GC:
// the check runs once a minute, but a collection only happens when the panel
// has actually been idle for the full window, at most once per window.
func idleRelease(ctx context.Context, last *atomic.Int64, log *slog.Logger) {
	const idleAfter = 10 * time.Minute
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	var lastRelease time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			idle := now.Sub(time.Unix(0, last.Load()))
			if idle < idleAfter || now.Sub(lastRelease) < idleAfter {
				continue
			}
			debug.FreeOSMemory()
			lastRelease = now
			log.Info("idle heap released", "idle", idle.Round(time.Second))
		}
	}
}
