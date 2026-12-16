// Package approvaltoken signs and verifies the single-use approval tokens the
// panel hands to the agent (docs/design/agent-api.md §4).
//
// A token is a compact JWT signed with Ed25519: three base64url segments
// without padding, header alg=EdDSA. Its claims bind one approved call to a
// client, a node, a tool and the exact request bytes, so a token cannot be
// spent on another call, on another node, or twice — the agent consumes the
// jti.
//
// This package holds only the claim shape and the crypto. Minting policy
// (whether the approval is real, how long it may live) belongs to the caller,
// and so does the replay store: nothing here remembers a jti.
package approvaltoken

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// Algorithm is the only JWS alg a token may carry. Ed25519's registered
	// JWA name is EdDSA; "Ed25519" is not a JWT algorithm.
	Algorithm = "EdDSA"
	// Type is the JOSE typ header.
	Type = "JWT"
	// Skew is how much clock drift is tolerated on exp and iat.
	Skew = 30 * time.Second
	// JTIBytes is the entropy of a jti: 16 bytes, 32 hex characters.
	JTIBytes = 16
	// HashPrefix marks an ArgsHash value.
	HashPrefix = "sha256:"
)

// Stable failures. Callers branch with errors.Is; the agent maps ErrExpired to
// approval_expired and the other two to approval_invalid.
var (
	// ErrInvalid is a malformed token or a missing required claim.
	ErrInvalid = errors.New("approvaltoken: invalid token")
	// ErrExpired is a well-formed token whose exp is past the allowed skew.
	ErrExpired = errors.New("approvaltoken: token expired")
	// ErrSignature is a well-formed token that the public key did not sign.
	ErrSignature = errors.New("approvaltoken: bad signature")
)

// Claims is one approval token's payload, with the short names of
// agent-api.md §4.2. IssuedAt and ExpiresAt are Unix seconds, not time.Time:
// the wire form is fixed, and a caller that needs a Time converts at the edge.
type Claims struct {
	Issuer     string `json:"iss"`
	Audience   string `json:"aud"`
	ClientID   string `json:"client_id"`
	ApprovalID string `json:"approval_id"`
	Tool       string `json:"tool"`
	ArgsHash   string `json:"args_hash"`
	NodeID     string `json:"node_id"`
	Actor      string `json:"actor"`
	Role       string `json:"role,omitempty"`
	Risk       string `json:"risk"`
	IssuedAt   int64  `json:"iat"`
	ExpiresAt  int64  `json:"exp"`
	JTI        string `json:"jti"`
	Reason     string `json:"reason,omitempty"`
}

// header is the JOSE header. Field order matches the documented shape; JSON
// object order is not significant, but a stable order keeps tokens diffable.
type header struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
	Kid string `json:"kid"`
}

// Sign returns the compact serialisation of c signed by priv.
//
// kid names the key in the agent's trust list; an empty kid would produce a
// token no agent can attribute, so it is rejected here rather than at verify
// time. iat and exp are written verbatim: choosing them is the caller's job.
func Sign(priv ed25519.PrivateKey, kid string, c Claims) (string, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return "", fmt.Errorf("%w: private key is %d bytes, want %d", ErrInvalid, len(priv), ed25519.PrivateKeySize)
	}
	if strings.TrimSpace(kid) == "" {
		return "", fmt.Errorf("%w: kid is empty", ErrInvalid)
	}
	head, err := json.Marshal(header{Alg: Algorithm, Typ: Type, Kid: kid})
	if err != nil {
		return "", fmt.Errorf("approvaltoken: marshal header: %w", err)
	}
	body, err := json.Marshal(c)
	if err != nil {
		return "", fmt.Errorf("approvaltoken: marshal claims: %w", err)
	}
	signing := b64(head) + "." + b64(body)
	sig := ed25519.Sign(priv, []byte(signing))
	return signing + "." + b64(sig), nil
}

// ParseVerify checks a compact token and returns its claims.
//
// The order is fixed so a failure is attributable: three segments, alg=EdDSA,
// signature, exp (with Skew), iat not in the future (with Skew), then the
// required claims. A signature failure never returns claims, even when the
// payload happened to parse — the caller must not act on unverified data.
func ParseVerify(pub ed25519.PublicKey, token string, now time.Time) (Claims, error) {
	var out Claims
	if len(pub) != ed25519.PublicKeySize {
		return out, fmt.Errorf("%w: public key is %d bytes, want %d", ErrInvalid, len(pub), ed25519.PublicKeySize)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return out, fmt.Errorf("%w: got %d segments (all non-empty required), want 3", ErrInvalid, len(parts))
	}

	var head header
	if err := decodeJSON(parts[0], &head); err != nil {
		return out, fmt.Errorf("%w: header: %v", ErrInvalid, err)
	}
	if head.Alg != Algorithm {
		return out, fmt.Errorf("%w: alg %q, want %q", ErrInvalid, head.Alg, Algorithm)
	}

	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return out, fmt.Errorf("%w: signature is not base64url: %v", ErrInvalid, err)
	}
	if len(sig) != ed25519.SignatureSize {
		return out, fmt.Errorf("%w: signature is %d bytes, want %d", ErrInvalid, len(sig), ed25519.SignatureSize)
	}
	if !ed25519.Verify(pub, []byte(parts[0]+"."+parts[1]), sig) {
		return out, ErrSignature
	}

	if err := decodeJSON(parts[1], &out); err != nil {
		return out, fmt.Errorf("%w: payload: %v", ErrInvalid, err)
	}
	if err := out.validate(now); err != nil {
		return out, err
	}
	return out, nil
}

// ArgsHash binds an approval to the exact bytes a client will send:
//
//	sha256:<hex> of SHA-256(method + "\n" + pathWithQuery + "\n" + body)
//
// pathWithQuery is the request target verbatim and body is the raw body;
// neither is normalised. Re-encoding JSON on one side and not the other is the
// classic way these hashes disagree (agent-api.md §4.3).
func ArgsHash(method, pathWithQuery string, body []byte) string {
	h := sha256.New()
	h.Write([]byte(method))
	h.Write([]byte("\n"))
	h.Write([]byte(pathWithQuery))
	h.Write([]byte("\n"))
	h.Write(body)
	return HashPrefix + hex.EncodeToString(h.Sum(nil))
}

// NewJTI returns a fresh one-time id: 16 random bytes as 32 hex characters.
func NewJTI() (string, error) { return RandomJTI() }

// RandomJTI is NewJTI under the name that states where the value comes from.
func RandomJTI() (string, error) {
	buf := make([]byte, JTIBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("approvaltoken: random jti: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// validate applies the time window and the required-field list of §4.2.
func (c Claims) validate(now time.Time) error {
	if c.ExpiresAt <= 0 {
		return fmt.Errorf("%w: exp is missing", ErrInvalid)
	}
	if now.After(time.Unix(c.ExpiresAt, 0).Add(Skew)) {
		return fmt.Errorf("%w: expired at %s", ErrExpired, time.Unix(c.ExpiresAt, 0).UTC().Format(time.RFC3339))
	}
	if c.IssuedAt <= 0 {
		return fmt.Errorf("%w: iat is missing", ErrInvalid)
	}
	if c.IssuedAt > now.Add(Skew).Unix() {
		return fmt.Errorf("%w: iat %s is in the future", ErrInvalid, time.Unix(c.IssuedAt, 0).UTC().Format(time.RFC3339))
	}
	for _, f := range []struct {
		name  string
		value string
	}{
		{"iss", c.Issuer},
		{"aud", c.Audience},
		{"client_id", c.ClientID},
		{"approval_id", c.ApprovalID},
		{"tool", c.Tool},
		{"args_hash", c.ArgsHash},
		{"node_id", c.NodeID},
		{"actor", c.Actor},
		{"risk", c.Risk},
		{"jti", c.JTI},
	} {
		if strings.TrimSpace(f.value) == "" {
			return fmt.Errorf("%w: %s is empty", ErrInvalid, f.name)
		}
	}
	return nil
}

func b64(raw []byte) string { return base64.RawURLEncoding.EncodeToString(raw) }

func decodeJSON(seg string, dst any) error {
	raw, err := base64.RawURLEncoding.DecodeString(seg)
	if err != nil {
		return fmt.Errorf("not base64url: %w", err)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("not JSON: %w", err)
	}
	return nil
}
