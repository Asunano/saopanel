package main

// The blocking half of serve(): one-shot boot GC, listen, TLS, and the
// signal/shutdown select. Kept out of serve.go so the lifecycle function stays
// inside the 60-line budget.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"runtime/debug"
	"sync/atomic"
	"time"

	"saopanel/internal/core/rt"
)

func (b *boot) serveHTTP(ctx context.Context, a *app, activity *atomic.Int64) error {
	// One-shot handback of the boot garbage (migrations, SQLite arenas, the
	// embedded SPA) before the first request, so a `ps` taken right after
	// startup sees the steady state, not the init peak.
	//
	// This is NOT tiny-only. Measured on this machine: the boot burst allocates
	// ~40MB of garbage in either profile; with GOGC=25 the second GC happens to
	// run at 39MB and reclaims it, with GOGC=50 the heap goal is 48MB so 43MB of
	// garbage just sits there (heap_alloc 43MB / RSS 53MB). The profile should
	// choose the steady-state budget, not whether boot garbage gets collected.
	// Still one-shot: 01 §1.2 row 9 forbids periodic forced collections.
	debug.FreeOSMemory()
	srv := b.newServer(ctx, a, activity)
	ln, err := net.Listen("tcp", b.listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", b.listen, err)
	}
	// Enforce 500 global / 50 per-IP live connections before the HTTP server
	// ever sees a socket. Loopback is exempt from the per-IP cap so local
	// health checks keep working under browser connection pressure.
	limiter := newConnLimiter(maxGlobalConnections, maxConnectionsPerIP)
	ln = &limitedListener{Listener: ln, lim: limiter}
	if b.panelTLS != nil {
		b.panelTLS.SetListenerWrapper(func(inner net.Listener) net.Listener {
			return &limitedListener{Listener: inner, lim: limiter}
		})
	}
	b.startPanelTLS(ctx, srv.Handler)
	b.logStarted(a)

	serveErr := make(chan error, 1)
	rt.Go("panel.http", func(context.Context) {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	})
	select {
	case <-ctx.Done():
		b.logger.Info("shutdown signal received")
	case err := <-serveErr:
		return fmt.Errorf("serve: %w", err)
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return b.shutdownPanelTLS(shutdownCtx, srv)
}
