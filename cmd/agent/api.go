package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"saopanel/internal/agentcore"
	"saopanel/internal/config"
	"saopanel/internal/core/store"
	"saopanel/internal/loglife"
	"saopanel/internal/paths"
	"saopanel/internal/selfbackup"
)

// apiShutdownTimeout bounds the drain after the agent's context is cancelled.
// P1 handlers are two read-only GETs, so five seconds is generous; a hung
// request must not hold the process open (§2.6: 30s is the request budget, not
// the shutdown budget).
const apiShutdownTimeout = 5 * time.Second

// startAgentAPI starts the loopback HTTP surface and returns the stop function
// the caller defers plus the actual bound origin, which is what the tunnel
// proxies to. Hello reports BaseURL, which may be advertise.
//
// db is the agent database (state/node.db): the write endpoints consume
// approval tokens into its approval_consumed table, so it is the same handle
// the audit writer will use and must stay open for the life of the listener.
//
// Ordering matters: it must run after paths.SetRoot (the default token path is
// derived from the installation root) and before agent.Run (Hello reports the
// address). A bind, token-permission or non-loopback failure is a startup
// failure: the agent does not run without the API it was asked to provide.
func startAgentAPI(ctx context.Context, a *agentcore.Agent, db *store.DB,
	cfg config.AgentAPI, life *loglife.Manager, backups *selfbackup.Service, logger *slog.Logger) (func(), string, error) {
	if !cfg.IsEnabled() {
		logger.Info("agent HTTP API disabled", "reason", "agent.api.enabled=false")
		// Consume SIGHUP: `systemctl reload` must not terminate this daemon.
		watchTLSReload(ctx, nil, logger)
		return func() {}, "", nil
	}
	tokenFile := prepareAgentAPI(cfg)
	srv, err := agentcore.NewAPIServer(a, agentcore.APIOptions{
		Listen:       cfg.ResolvedListen(),
		Advertise:    cfg.ResolvedAdvertise(),
		Transport:    cfg.ResolvedTransport(),
		CertFile:     cfg.CertFile,
		KeyFile:      cfg.KeyFile,
		ClientCAFile: cfg.ClientCAFile,
		TokenFile:    tokenFile,
		Logger:       logger,
		DB:           db,
		LogLifecycle: life,
		PanelBackups: backups,
		FullRoot:     true, // P9-5: the administrator file manager is full root.
	})
	if err != nil {
		return nil, "", fmt.Errorf("agent api: %w", err)
	}
	if err := srv.Start(); err != nil {
		return nil, "", fmt.Errorf("agent api: %w", err)
	}
	// Hello carries the advertised origin, or the bound address when advertise
	// is unset: an mTLS node must report https or the panel would dial a TLS
	// port as plaintext. The tunnel gets LocalURL instead, because advertise
	// may name a NAT/DNS endpoint this process cannot reach itself.
	localURL := srv.LocalURL()
	a.SetAPIAddr(srv.BaseURL())
	announceAPISurface(ctx, srv, cfg, localURL, tokenFile, logger)

	// Settle what a previous process left pending. The pass runs after the
	// listener is up and never delays startup: the immediate one answers the
	// panel's first read with whatever the last process managed to commit,
	// and the loop wakes every five minutes without a configuration item.
	go startAPIBackgroundLoops(ctx, srv)

	var once sync.Once
	stop := func() {
		once.Do(func() {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), apiShutdownTimeout)
			defer cancel()
			if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
				logger.Warn("agent HTTP API shutdown", "err", err)
			}
		})
	}
	// Shut down on cancellation too: a listener must not outlive a stuck link.
	go func() {
		<-ctx.Done()
		stop()
	}()
	return stop, localURL, nil
}

func startAPIBackgroundLoops(ctx context.Context, srv *agentcore.APIServer) {
	go srv.ReconcileLoop(ctx, agentcore.SiteReconcileEvery)
	go srv.CertificateRenewLoop(ctx, agentcore.CertificateRenewEvery)
}

// prepareAgentAPI applies the app-index defaults and resolves the token path
// before NewAPIServer builds the index manager from the environment.
func prepareAgentAPI(cfg config.AgentAPI) string {
	applyAppIndexDefaults()
	return cfg.ResolvedTokenFile()
}

// announceAPISurface reports the bound origin and installs the SIGHUP reload.
// On loopback there is nothing to reload, but the signal is still consumed:
// `systemctl reload` must not turn into a restart-by-signal for an agent that
// never opted into mTLS.
func announceAPISurface(ctx context.Context, srv *agentcore.APIServer, cfg config.AgentAPI,
	localURL, tokenFile string, logger *slog.Logger) {
	srv.WarmAppIndex(ctx)
	logger.Info("agent HTTP API listening", "addr", srv.Addr(),
		"transport", cfg.ResolvedTransport(), "url", srv.BaseURL(),
		"local_url", localURL, "token_file", tokenFile)
	watchTLSReload(ctx, srv, logger)
}

func newAgentLogLife(cfg config.LogLifecycle, configPath string, logger *slog.Logger) (*loglife.Manager, error) {
	life, err := loglife.New(loglife.Options{
		Policy:       config.Config{LogLifecycle: cfg}.LogLifecycleSettings(paths.Log(), paths.SiteLogs()),
		AllowedRoots: []string{paths.Log(), paths.SiteLogs()},
		ConfigPath:   configPath,
		Logger:       logger,
	})
	if err != nil {
		return nil, fmt.Errorf("log lifecycle: %w", err)
	}
	return life, nil
}
