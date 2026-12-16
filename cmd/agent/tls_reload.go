package main

// SIGHUP reload for the agent's mTLS listener (P8-5 rotation). The certificate
// files are also noticed by the handshake hook, so SIGHUP is not required for a
// rotation to take effect; it is the explicit, scriptable nudge (systemctl
// reload) and the way to re-read a file whose content changed without its
// (mtime, size) signature moving.

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"saopanel/internal/agentcore"
)

// watchTLSReload registers SIGHUP on the process. The goroutine owns the
// subscription: it stops receiving when ctx ends, which is the same context the
// listener shuts down with.
func watchTLSReload(ctx context.Context, srv *agentcore.APIServer, logger *slog.Logger) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGHUP)
	hasTLS := func() bool { return srv != nil && srv.HasTLS() }
	reload := func() error {
		if srv == nil {
			return nil
		}
		return srv.ReloadTLS()
	}
	go func() {
		defer signal.Stop(ch)
		reloadOnSignal(ctx, hasTLS, reload, ch, logger)
	}()
}

// reloadOnSignal is the loop without the process-global signal call, so tests
// can drive it with a channel. A failed reload is logged and the loop keeps
// serving the previous identity: the next SIGHUP retries, and a handshake would
// have retried it already.
func reloadOnSignal(ctx context.Context, hasTLS func() bool, reload func() error,
	sig <-chan os.Signal, logger *slog.Logger) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-sig:
			if !hasTLS() {
				logger.Debug("agent SIGHUP: no mTLS listener to reload")
				continue
			}
			if err := reload(); err != nil {
				logger.Error("agent API TLS reload failed; previous certificate remains active", "err", err)
				continue
			}
			logger.Info("agent API TLS material reloaded on SIGHUP")
		}
	}
}
