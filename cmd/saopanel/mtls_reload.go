package main

// SIGHUP reload for the panel's node mTLS client (P8-5 rotation). The transport
// also notices a replaced cert/key/CA on the next mTLS call, so this watcher is
// the explicit `systemctl reload` path: it reports a failed read immediately
// instead of leaving the operator to discover it in a later request.

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"saopanel/internal/bff"
)

// watchMTLSReload always consumes SIGHUP so `systemctl reload` cannot become a
// restart-by-signal. Without an mTLS identity the reload is a logged no-op.
func watchMTLSReload(ctx context.Context, client *bff.Client, logger *slog.Logger) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGHUP)
	go func() {
		defer signal.Stop(ch)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ch:
				if !client.HasMTLS() {
					logger.Debug("panel SIGHUP: no mTLS client identity is configured")
					continue
				}
				if err := client.ReloadMTLS(); err != nil {
					logger.Error("panel mTLS client reload failed; mTLS calls fail closed until the files parse", "err", err)
					continue
				}
				logger.Info("panel mTLS client certificate reloaded on SIGHUP")
			}
		}
	}()
}
