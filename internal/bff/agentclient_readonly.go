package bff

// The read-only panel's credential: instead of the static local-admin token,
// each call carries a short-lived client JWT that names one node and read
// scopes only (docs/design/agent-api.md §3.1-3.3). The methods hang off
// credentials rather than the client so whichever transport performs a call
// mints the same token from the same state.

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"time"

	"saopanel/pkg/clientjwt"
)

// clientJWTLifetime is §3.1's short window for a panel-minted client token.
// The panel mints one per call, so a minute of clock skew still leaves ample
// validity and no token is reused long enough to matter.
const clientJWTLifetime = 5 * time.Minute

// checkReadOnly refuses a call the read-only credential cannot make: a
// mutation never reaches an agent, and a read must name the node its JWT binds.
func (cr *credentials) checkReadOnly(method, nodeID string) error {
	if method != http.MethodGet && method != http.MethodHead {
		return fmt.Errorf("%w: method %q is not allowed", ErrReadOnly, method)
	}
	if strings.TrimSpace(nodeID) == "" {
		return fmt.Errorf("%w: read-only mode needs the target node id", ErrRequestInvalid)
	}
	return nil
}

// mintClientJWT signs one short-lived read-only client token for nodeID. It
// binds the audience and node_id to the same node, derives the kid from the
// panel key's public half, and carries the configured read-only scopes. A
// missing key or client id fails closed: the panel is up but cannot prove a
// read.
func (cr *credentials) mintClientJWT(nodeID string) (string, error) {
	if cr.signer == nil || len(cr.signer.Private) == 0 {
		return "", fmt.Errorf("%w: %w: no panel signing key is loaded", ErrReadOnly, ErrApprovalUnavailable)
	}
	if cr.readOnlyClientID == "" {
		return "", fmt.Errorf("%w: client id is empty", ErrReadOnly)
	}
	if len(cr.readOnlyScopes) == 0 {
		return "", fmt.Errorf("%w: no read scopes are configured", ErrReadOnly)
	}
	jti, err := newJTI()
	if err != nil {
		return "", fmt.Errorf("%w: mint jti: %v", ErrReadOnly, err)
	}
	now := time.Now()
	token, err := clientjwt.Sign(cr.signer.Private, clientjwt.Claims{
		Issuer:    "saopanel",
		Audience:  "agent:" + nodeID,
		Subject:   cr.readOnlyClientID,
		ClientID:  cr.readOnlyClientID,
		Role:      "reader",
		Scopes:    append([]string(nil), cr.readOnlyScopes...),
		NodeID:    nodeID,
		IssuedAt:  now.Unix(),
		ExpiresAt: now.Add(clientJWTLifetime).Unix(),
		JTI:       jti,
	})
	if err != nil {
		return "", fmt.Errorf("%w: sign client jwt: %v", ErrReadOnly, err)
	}
	return token, nil
}

// newJTI is a 128-bit random token id, the same entropy approval tokens use.
func newJTI() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
