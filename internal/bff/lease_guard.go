package bff

// The data-plane guard. It wraps whichever Transport Client has installed
// (loopback, tunnel-with-loopback-fallback, or a future mTLS transport), so
// every panel-originated mutation passes one lease check and every read passes
// none. Ordering is the point: EnsureWrite runs before the inner transport
// reads a token or mints an approval, so a refused write cannot touch a node
// or consume an approval.
//
// Agent-internal writes do not travel through this Client: the tunnel carries
// the panel's ProxyRequest, and the agent's own approval/idempotency handling
// is unchanged. This guard leases only calls the panel BFF originates.

import (
	"context"
	"net/http"
	"strings"
)

// UseWriterLease wraps the installed transport with the node-level single-
// writer gate. Call it after UseTunnel so the tunnel (and its loopback
// fallback) stays inside the guard. A nil keeper is ignored rather than
// replacing a working data plane with an unguarded one.
func (c *Client) UseWriterLease(keeper *LeaseKeeper) {
	if keeper == nil || c.transport == nil {
		return
	}
	c.installTransport(&writerLeaseTransport{inner: c.transport, keeper: keeper, creds: c.creds})
}

// writerLeaseTransport is the Transport decorator. It reads the shared
// credential state only to recognise a read-only panel: such a panel has no
// write credential at all, so a lease acquisition would be a side effect for a
// call that is about to answer 403.
type writerLeaseTransport struct {
	inner  Transport
	keeper *LeaseKeeper
	creds  *credentials
}

// compile-time proof the decorator keeps the same two-method contract.
var _ Transport = (*writerLeaseTransport)(nil)

// Do checks the lease before a mutation and delegates reads untouched.
func (t *writerLeaseTransport) Do(ctx context.Context, nodeID, addr string, pr ProxyRequest) (Response, error) {
	if !t.requiresLease(pr.Method) {
		return t.inner.Do(ctx, nodeID, addr, pr)
	}
	if err := t.keeper.EnsureWrite(ctx, nodeID); err != nil {
		return Response{}, err
	}
	return t.inner.Do(ctx, nodeID, addr, pr)
}

// Stream does the same for a long-lived call. Today the streaming surface is
// read-only (log tail, downloads), but a future streamed mutation must not be
// the one hole in the gate.
func (t *writerLeaseTransport) Stream(ctx context.Context, nodeID, addr string, pr ProxyRequest) (*http.Response, error) {
	if !t.requiresLease(pr.Method) {
		return t.inner.Stream(ctx, nodeID, addr, pr)
	}
	if err := t.keeper.EnsureWrite(ctx, nodeID); err != nil {
		return nil, err
	}
	return t.inner.Stream(ctx, nodeID, addr, pr)
}

// requiresLease is the exact method classification: GET/HEAD and an empty
// (defaults to GET) method bypass it, as does every unsupported method, which
// the inner transport rejects without touching a node. A read-only panel also
// bypasses the lease so its write fails with the original 403 credential
// error and leaves no lease side effect.
func (t *writerLeaseTransport) requiresLease(method string) bool {
	if t.creds != nil && t.creds.readOnly {
		return false
	}
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}
