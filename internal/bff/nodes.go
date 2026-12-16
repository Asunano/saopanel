package bff

// Per-node data-plane routing (P8-5): nodes.api_transport names the transport,
// so one Client can call loopback, tunnel and mTLS nodes without a caller in
// internal/api knowing which is which. The source is the node registry behind a
// composition-root adapter; the BFF never imports the control plane.

import (
	"context"
	"fmt"
	"net/http"
)

// NodeTransportSource reports a node's durable api_transport. The empty string
// means "no opinion" and keeps the existing transport, which is what a node
// known only to a live session gets.
type NodeTransportSource interface {
	APITransport(nodeID string) string
}

// routeTransport sits outside the tunnel/loopback transport and sends only
// api_transport=mtls calls to the mTLS client. It deliberately has no fallback:
// a nil mTLS transport is a configuration error, not a reason to reach the
// node over a tunnel or its own loopback address.
type routeTransport struct {
	source NodeTransportSource
	mtls   Transport
	inner  Transport
}

var _ Transport = (*routeTransport)(nil)

func newRouteTransport(source NodeTransportSource, mtls, inner Transport) *routeTransport {
	return &routeTransport{source: source, mtls: mtls, inner: inner}
}

// transportFor picks the wire for one node. A node with an unknown or empty
// transport keeps the pre-P8 path.
func (t *routeTransport) transportFor(nodeID string) Transport {
	if t.source != nil && t.source.APITransport(nodeID) == APITransportMTLS {
		return t.mtls
	}
	return t.inner
}

func (t *routeTransport) Do(ctx context.Context, nodeID, addr string, pr ProxyRequest) (Response, error) {
	next := t.transportFor(nodeID)
	if next == nil {
		return Response{}, t.refuseMTLS(nodeID)
	}
	return next.Do(ctx, nodeID, addr, pr)
}

func (t *routeTransport) Stream(ctx context.Context, nodeID, addr string, pr ProxyRequest) (*http.Response, error) {
	next := t.transportFor(nodeID)
	if next == nil {
		return nil, t.refuseMTLS(nodeID)
	}
	return next.Stream(ctx, nodeID, addr, pr)
}

func (t *routeTransport) refuseMTLS(nodeID string) error {
	return fmt.Errorf("%w: node %s requires mTLS and no panel client certificate is configured",
		ErrAgentAPIUnavailable, nodeID)
}
