package bff

// The data plane is replaceable: Client delegates every call to a Transport.
// LoopbackTransport is the only implementation today — plain HTTP to a loopback
// agent API. P8-3 adds a tunnel transport behind the same two methods, so no
// caller in internal/api changes when the wire does.
//
// The interface is deliberately two methods over the existing ProxyRequest and
// Response types, and it owns the mechanics of the wire, not policy: address
// validation, the per-call budget, the response bound and the outgoing headers.
// Authentication/RBAC decisions stay in internal/api, and the panel-side
// credential state stays in credentials.go, which the transport reads.

import (
	"context"
	"net/http"
)

// Transport performs one agent API call. nodeID is the routing key — the node
// registry's id, which a tunnel transport looks its connection up by — and addr
// is the registry address, which only the loopback transport requires to be
// loopback HTTP. Both travel per call because one Client serves every node.
type Transport interface {
	// Do performs one call and returns the agent's answer. A non-2xx status is
	// a normal Response; only transport faults are errors.
	Do(ctx context.Context, nodeID, addr string, req ProxyRequest) (Response, error)
	// Stream opens one long-lived call and returns the response with its body
	// unread: the caller copies and closes it.
	Stream(ctx context.Context, nodeID, addr string, req ProxyRequest) (*http.Response, error)
}

// compile-time proof the default transport satisfies the interface.
var _ Transport = (*LoopbackTransport)(nil)
