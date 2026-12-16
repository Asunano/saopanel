package main

// P8-2b: run the outbound /agent/tunnel data plane inside the real agent.
//
// The tunnel is transport, not a second control link. The panel authenticates
// the node and binds the connection; this side only replays REQUEST frames
// against its own loopback API (internal/agentcore/tunnel_proxy.go). Wiring it
// therefore owns exactly three decisions:
//
//   - it exists only when agent.api is enabled with the loopback transport:
//     without the listener there is nothing to proxy to, and without its token
//     file there is no credential to inject. mTLS disables it (P8-5 hardening):
//     the proxy only speaks plaintext HTTP and mTLS accepts no such hop;
//   - it dials the same panel and the same node credential as the control link,
//     re-reading the credential file on every dial so an enrollment rotation is
//     visible without a restart;
//   - it starts after the listener is bound and runs in the background, so a
//     panel that is down costs the data plane, never the agent (plan 20 §8).

import (
	"context"
	"log/slog"
	"os"
	"strings"

	"saopanel/internal/agentcore"
	"saopanel/internal/config"
	"saopanel/internal/core/rt"
)

// agentTunnelOptions is the startup contract of the tunnel, kept pure so it can
// be tested without a panel. The bool answers "should the tunnel run at all":
// false means agent.api.enabled=false, and the caller starts nothing.
//
// MaxStreamBytes stays zero on purpose: the client default is the plan's
// 8 GiB/stream (plan 20 §6.1), and the agent config has no tunnel key yet, so a
// second configuration answer here would be invention, not configuration.
func agentTunnelOptions(apiAddr, server, tokenFile, fallbackToken string,
	cfg config.AgentAPI, logger *slog.Logger) (agentcore.TunnelOptions, bool) {
	if !cfg.IsEnabled() {
		return agentcore.TunnelOptions{}, false
	}
	// P8-5 mutual exclusion: the tunnel proxy speaks plaintext HTTP to the
	// agent's own listener. A transport: mtls listener only accepts HTTPS with
	// a trusted client certificate, so a tunnel would either fail forever or
	// ask us to weaken TLS. The panel calls the advertised mTLS origin directly
	// instead; no tunnel is started.
	if cfg.ResolvedTransport() == config.AgentAPITransportMTLS {
		return agentcore.TunnelOptions{}, false
	}
	return agentcore.TunnelOptions{
		Server: server,
		// Fallback only: NodeToken is what the client asks on every dial.
		Token:        fallbackToken,
		NodeToken:    nodeTokenProvider(tokenFile, fallbackToken),
		Version:      Version,
		APIAddr:      apiAddr,
		APITokenFile: cfg.ResolvedTokenFile(),
		Logger:       logger,
	}, true
}

// startAgentTunnel builds and launches the client. It must run after
// startAgentAPI with the actual bound origin (never the advertised address:
// advertise may name a NAT/DNS endpoint the node itself cannot dial). It
// returns no error: the control link is the agent's lifeline, so a tunnel that
// cannot even be constructed is a logged degradation, not a startup failure.
func startAgentTunnel(ctx context.Context, apiAddr, server, tokenFile, fallbackToken string,
	cfg config.AgentAPI, logger *slog.Logger) {
	if !cfg.IsEnabled() {
		logger.Info("agent tunnel disabled", "reason", "agent.api.enabled=false")
		return
	}
	if cfg.ResolvedTransport() == config.AgentAPITransportMTLS {
		// The startup log is the proof an operator needs: an mTLS node never
		// dials /agent/tunnel, so one failed data-plane path is impossible.
		logger.Info("agent tunnel disabled", "reason", "agent.api.transport=mtls")
		return
	}
	opts, enabled := agentTunnelOptions(apiAddr, server, tokenFile, fallbackToken, cfg, logger)
	if !enabled {
		logger.Info("agent tunnel disabled", "reason", "agent.api is not enabled")
		return
	}
	// A bound address is the proof the listener exists. Dialling the client's
	// default port instead would be a guess that happens to work on the stock
	// layout and proxies nowhere on a custom one.
	if strings.TrimSpace(opts.APIAddr) == "" {
		logger.Warn("agent tunnel not started", "reason", "agent API address is unknown")
		return
	}
	client, err := agentcore.NewTunnelClient(opts)
	if err != nil {
		logger.Warn("agent tunnel not started", "err", err, "server", server)
		return
	}
	logger.Info("agent tunnel started", "url", client.TunnelURL(), "api_addr", opts.APIAddr)
	rt.Go("agent.tunnel", func(context.Context) {
		// Run owns reconnect: a dropped panel is normal traffic, not an error to
		// propagate. Capture the process context so shutdown closes the socket
		// instead of the rt task's background one.
		if err := client.Run(ctx); err != nil {
			logger.Error("agent tunnel stopped", "err", err)
		}
	})
}

// nodeTokenProvider returns the credential the control link is using now. The
// enrollment handshake persists a fresh nct_ to tokenFile before the next
// reconnect, so reading that file on every dial makes the rotation visible to
// the tunnel without a restart. fallback covers an agent whose token came from
// -token/config and has no file. An empty result is left for the client's
// constructor to reject rather than dialling with no credential.
func nodeTokenProvider(tokenFile, fallback string) func() string {
	tokenFile = strings.TrimSpace(tokenFile)
	fallback = strings.TrimSpace(fallback)
	return func() string {
		if tokenFile != "" {
			if raw, err := os.ReadFile(tokenFile); err == nil {
				if token := strings.TrimSpace(string(raw)); token != "" {
					return token
				}
			}
		}
		return fallback
	}
}
