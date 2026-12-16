package bff

// buildAgentCall is the shared front half of an HTTP agent call. It validates
// the target for the selected transport, applies the read-only/method/path
// contract, reads the credential and mints the approval header. The wire half
// (client, body bound, stream lifetime) stays with each transport.
//
// Both HTTP transports share this so the panel cannot authenticate or sign a
// call differently just because it chose loopback or mTLS.

import (
	"context"
	"fmt"
	"net/http"
)

// buildAgentCall returns the outbound request, its base origin and its
// correlation id. All failures are panel-side errors before the wire.
func buildAgentCall(ctx context.Context, cr *credentials, nodeID, addr string,
	pr ProxyRequest, transport string) (*http.Request, string, string, error) {
	base, err := validateAddr(addr, transport)
	if err != nil {
		return nil, "", "", err
	}
	method, agentPath, err := proxyCallTarget(cr, nodeID, pr)
	if err != nil {
		return nil, "", "", err
	}
	credential, err := cr.credentialFor(nodeID)
	if err != nil {
		return nil, "", "", err
	}
	req, err := outboundRequest(ctx, base, method, agentPath, credential, pr)
	if err != nil {
		return nil, "", "", fmt.Errorf("%w: %v", ErrAgentAPIUnavailable, err)
	}
	if err := cr.applyApproval(req, pr); err != nil {
		return nil, "", "", err
	}
	rid := proxyRequestID(ctx, pr)
	req.Header.Set("X-Request-Id", rid)
	return req, base, rid, nil
}
