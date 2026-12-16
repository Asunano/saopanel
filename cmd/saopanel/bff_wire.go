package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"saopanel/internal/bff"
	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/panelkey"
	"saopanel/internal/paths"
	"saopanel/internal/tunnel"
)

// newNodeTunnelHub builds the panel /agent/tunnel endpoint. It authenticates the
// nct_ credential against the node registry and keeps one live tunnel per
// NodeID; the hub closes a node's tunnel when the node is retired or revoked.
func newNodeTunnelHub(b *boot, reg *nodehub.Registry) *nodehub.TunnelHub {
	return nodehub.NewTunnelHub(nodehub.TunnelOptions{Logger: b.logger, Registry: reg})
}

// nodeTunnelHub adapts nodehub.TunnelHub to the narrow interface internal/bff
// declares for the data plane. The adapter lives at the composition root so the
// BFF package never imports the control plane and its storage.
type nodeTunnelHub struct{ hub *nodehub.TunnelHub }

// nodeAPITransportSource exposes the durable per-node data-plane choice to the
// BFF routing layer. It reads the registry's in-memory row; an unknown node is
// the empty string, which keeps the pre-P8 path (and its fail-closed tunnel
// requirement) unchanged.
type nodeAPITransportSource struct{ reg *nodehub.Registry }

func (s nodeAPITransportSource) APITransport(nodeID string) string {
	if s.reg == nil {
		return ""
	}
	rec, ok := s.reg.Get(nodeID)
	if !ok {
		return ""
	}
	return rec.APITransport
}

// TunnelLive reports whether the node has a live tunnel connection.
func (a nodeTunnelHub) TunnelLive(nodeID string) bool { return a.hub.TunnelLive(nodeID) }

// TunnelRequired reports whether the node must be reached over the tunnel.
// A tunnel-required node with no live connection answers 503 instead of
// falling back to a loopback address that belongs to the node, not the panel.
func (a nodeTunnelHub) TunnelRequired(nodeID string) bool { return a.hub.TunnelRequired(nodeID) }

// OpenTunnel opens one stream on the node's tunnel.
func (a nodeTunnelHub) OpenTunnel(ctx context.Context, nodeID string, meta tunnel.RequestMeta) (bff.TunnelStream, error) {
	st, err := a.hub.OpenTunnel(ctx, nodeID, meta)
	if err != nil {
		return nil, err
	}
	return st, nil
}

// newBFF builds the panel-side agent API client. The token path is resolved at
// call time, after paths.SetRoot (resolve() has already run by the time newApp
// builds the client), so --root and SAOPANEL_ROOT are honoured.
//
// The signing key is loaded here and nowhere else: without it the client still
// answers reads, but every write that needs an approval header fails closed with
// 503 agent_api_unavailable rather than reaching a node unsigned.
//
// SAOPANEL_READ_ONLY=1 switches to the P5b read-only mode: node reads carry a
// short-lived client JWT (client id pc_<hostname>, scope *:read) instead of the
// static token, so the same panel can be deployed where the agent trusts only a
// read-only key. Signing still needs the panel key, so it is loaded before the
// mode can serve anything; without it reads answer 503.
//
// P8-3 installs the tunnel transport behind the same Transport interface. It
// keeps the loopback transport as its fallback for nodes that are still
// loopback-only; a node that has used a tunnel (or is configured tunnel/mtls)
// never falls back to a loopback address that only exists on that node.
// Tunnel mode changes no caller and no credential.
//
// P8-4 wraps that transport with the node writer-lease guard. The keeper is
// returned so the caller can run its 30s renew loop and release held leases on
// shutdown; the guard is installed even when the signing key is missing,
// because the key failure must not turn every mutation into an unguarded call.
func newBFF(b *boot, tunnels *nodehub.TunnelHub, registry *nodehub.Registry) (*bff.Client, *bff.LeaseKeeper, error) {
	client := bff.New(paths.AgentAPIToken(), b.logger)
	if tunnels != nil {
		client.UseTunnel(nodeTunnelHub{hub: tunnels})
		b.logger.Info("node tunnel transport installed; loopback fallback limited to never-tunneled loopback nodes")
	}
	// P8-5: nodes.api_transport=mtls select the panel's mTLS client, installed
	// outside tunnel/loopback so an mTLS node can never fall back to either.
	// With no client certificate configured the route still installs and such a
	// node answers 503 instead of silently using the wrong wire.
	mtls := b.cfg.Nodes.MTLS
	if mtls.Configured() {
		b.logger.Info("node mTLS client configured; certificate loads on the first mtls call",
			"cert_file", mtls.CertFile, "ca_file", mtls.CAFile)
	} else {
		b.logger.Info("node mTLS not configured; nodes with api_transport=mtls will answer 503")
	}
	client.UseMTLS(nodeAPITransportSource{reg: registry}, bff.MTLSOptions{
		CertFile: mtls.CertFile, KeyFile: mtls.KeyFile, CAFile: mtls.CAFile, Logger: b.logger,
	})
	readOnly := strings.TrimSpace(os.Getenv("SAOPANEL_READ_ONLY")) == "1"
	clientID := ""
	if readOnly {
		hostname, err := os.Hostname()
		if err != nil {
			b.logger.Warn("read-only panel: hostname unavailable; node reads will fail closed", "err", err)
		}
		clientID = strings.TrimSpace(os.Getenv("SAOPANEL_READ_ONLY_CLIENT_ID"))
		if clientID == "" {
			clientID = "pc_" + hostname
		}
		client.SetReadOnly(clientID, []string{"*:read"})
	}
	leaseKeeper, err := newWriterLeaseKeeper(b, registry)
	if err != nil {
		return nil, nil, err
	}
	client.UseWriterLease(leaseKeeper)
	b.logger.Info("node write lease guard installed",
		"panel_id", leaseKeeper.PanelID(), "ttl", bff.DefaultWriterLeaseTTL.String(),
		"renew_every", bff.DefaultWriterLeaseRenewEvery.String())
	key, err := panelkey.LoadOrCreate(paths.Root())
	if err != nil {
		if readOnly {
			b.logger.Warn("read-only panel: panel signing key unavailable; node reads will answer 503", "err", err)
		} else {
			b.logger.Warn("panel approval key unavailable: node writes will answer 503", "err", err)
		}
		return client, leaseKeeper, nil
	}
	client.SetSigner(key)
	if readOnly {
		b.logger.Info("read-only panel mode: node reads use signed client JWTs", "client_id", clientID)
	}
	return client, leaseKeeper, nil
}

// newWriterLeaseKeeper builds the P8-4 holder identity from panel.id. An empty
// or unsafe id fails startup in config.Load; reaching here empty is a wiring
// bug, and NewLeaseKeeper refuses it rather than leasing under an empty holder.
func newWriterLeaseKeeper(b *boot, registry *nodehub.Registry) (*bff.LeaseKeeper, error) {
	keeper, err := bff.NewLeaseKeeper(bff.LeaseKeeperOptions{
		Store:      nodeLeaseStore{reg: registry},
		PanelID:    b.cfg.Panel.ID,
		TTL:        bff.DefaultWriterLeaseTTL,
		RenewEvery: bff.DefaultWriterLeaseRenewEvery,
		Logger:     b.logger,
	})
	if err != nil {
		return nil, fmt.Errorf("node writer lease guard: %w", err)
	}
	return keeper, nil
}
