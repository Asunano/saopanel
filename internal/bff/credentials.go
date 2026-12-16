package bff

// The panel-side credential state one agent call needs, in one place. It lives
// apart from the client facade and from any transport so both read one
// instance: New hand the same *credentials to the loopback transport, which is
// why SetSigner and SetReadOnly on the client reach whichever transport
// performs the call, and why a future transport mints exactly the same headers
// without restating the rules.
//
// The credential itself (§3.4 static local-admin token, §3.1-3.3 read-only
// client JWT) and the approval token (§4) are minted here; whether a call is
// allowed stays in internal/api.

import (
	"fmt"
	"os"
	"strings"

	"saopanel/internal/core/panelkey"
)

type credentials struct {
	// tokenFile is the per-node static local-admin token. It is read per
	// request so rotation needs no restart, and never read in read-only mode.
	tokenFile string
	// signer mints approval tokens and read-only client JWTs. Nil means a call
	// that needs one fails closed instead of reaching a node unsigned.
	signer *panelkey.Key
	// readOnly switches authentication from the static token to a short-lived
	// client JWT carrying read scopes only.
	readOnly         bool
	readOnlyClientID string
	readOnlyScopes   []string
}

func newCredentials(tokenFile string) *credentials {
	return &credentials{tokenFile: strings.TrimSpace(tokenFile)}
}

// setReadOnly is SetReadOnly's state change: the token file is never read
// afterwards, so an empty clientID fails the read closed instead of falling
// back to the admin token.
func (cr *credentials) setReadOnly(clientID string, scopes []string) {
	cr.readOnly = true
	cr.readOnlyClientID = strings.TrimSpace(clientID)
	cr.readOnlyScopes = append([]string(nil), scopes...)
}

// readToken reads the per-node local-admin token: 0640 group read is the grant
// (path-model §4), group write/execute and world bits fail, 0600 is repaired.
func (cr *credentials) readToken() (string, error) {
	if cr.tokenFile == "" {
		return "", fmt.Errorf("%w: agent api token file is not configured", ErrAgentAPIUnavailable)
	}
	fi, err := os.Stat(cr.tokenFile)
	if err != nil {
		return "", fmt.Errorf("%w: read agent api token: %v", ErrAgentAPIUnavailable, err)
	}
	if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("%w: agent api token is not a regular file", ErrAgentAPIUnavailable)
	}
	if perm := fi.Mode().Perm(); perm&0o007 != 0 || perm&0o030 != 0 {
		return "", fmt.Errorf("%w: agent api token is mode %04o, want 0640 (group read only)", ErrAgentAPIUnavailable, perm)
	}
	raw, err := os.ReadFile(cr.tokenFile)
	if err != nil {
		return "", fmt.Errorf("%w: read agent api token: %v", ErrAgentAPIUnavailable, err)
	}
	token := strings.TrimSpace(string(raw))
	if token == "" {
		return "", fmt.Errorf("%w: agent api token is empty", ErrAgentAPIUnavailable)
	}
	return token, nil
}

// credentialFor picks the credential the mode is configured for: a minted
// read-only client JWT, or the per-node static local-admin token.
func (cr *credentials) credentialFor(nodeID string) (string, error) {
	if cr.readOnly {
		return cr.mintClientJWT(strings.TrimSpace(nodeID))
	}
	return cr.readToken()
}
