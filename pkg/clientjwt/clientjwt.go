// Package clientjwt signs and verifies the short-lived panel-to-agent JWTs of
// docs/design/agent-api.md §3.1-3.3: compact Ed25519 (alg=EdDSA) tokens that
// bind one client to one node for a few minutes and may carry only read scopes.
//
// It is deliberately separate from pkg/approvaltoken: approval tokens bind one
// write call's bytes, while a client JWT authenticates a client. Neither accepts
// the other's claims; trust-list and minting policy belong to the agent/panel.
package clientjwt

import (
	"crypto/ed25519"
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
	// Algorithm is the only JWS alg a client token may carry: EdDSA, not "Ed25519".
	Algorithm = "EdDSA"
	// Type is the JOSE typ header.
	Type = "JWT"
	// Skew is the clock drift tolerated on exp, iat and nbf (§3.1: ±60 s).
	Skew = 60 * time.Second
	// KeyIDPrefix starts every derived kid in the panel key registry.
	KeyIDPrefix = "pk_"
	// keyIDHexChars is how much of the public-key SHA-256 makes a kid.
	keyIDHexChars = 16
	// wildcardRead covers every <domain>:read scope and nothing else.
	wildcardRead = "*:read"
	readSuffix   = ":read"
	// audiencePrefix is the documented aud shape: agent:<node_id>.
	audiencePrefix = "agent:"
)

// Stable failures. Callers branch with errors.Is; ErrAudience covers both the
// aud and node_id binding.
var (
	// ErrMalformed is not a compact JWT, not EdDSA, not JSON, a bad key, or a missing claim.
	ErrMalformed = errors.New("clientjwt: malformed token")
	// ErrSignature is a well-formed token the public key did not sign.
	ErrSignature = errors.New("clientjwt: bad signature")
	// ErrExpired is a token whose exp is past the allowed skew.
	ErrExpired = errors.New("clientjwt: token expired")
	// ErrAudience is an aud or node_id that does not match this agent.
	ErrAudience = errors.New("clientjwt: audience or node mismatch")
	// ErrScope is an empty, non-read or ungranted scope.
	ErrScope = errors.New("clientjwt: scope not allowed")
	// ErrNotYetValid is an iat or nbf more than Skew in the future.
	ErrNotYetValid = errors.New("clientjwt: token not yet valid")
)

// Claims is one client token's payload (§3.2). Times are Unix seconds, not
// time.Time: callers convert at the edge. Role is audit-only; it never authorises.
type Claims struct {
	Issuer        string   `json:"iss"`
	Audience      string   `json:"aud"`
	Subject       string   `json:"sub"`
	ClientID      string   `json:"client_id"`
	Role          string   `json:"role"`
	Scopes        []string `json:"scopes"`
	NodeID        string   `json:"node_id"`
	IssuedAt      int64    `json:"iat"`
	ExpiresAt     int64    `json:"exp"`
	NotBefore     int64    `json:"nbf,omitempty"`
	JTI           string   `json:"jti"`
	ClientVersion string   `json:"client_version,omitempty"`
}

// VerifyOptions is the agent's side of the contract. Audience and NodeID are
// both required and must name the same node: an empty expectation must not
// silently disable the check. Now zero means time.Now; RequiredScope is a read scope.
type VerifyOptions struct {
	Now           time.Time
	Audience      string
	NodeID        string
	RequiredScope string
}

// header is the JOSE header. Field order is stable so tokens stay diffable.
type header struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
	Kid string `json:"kid"`
}

// Sign returns the compact serialisation of claims signed by priv. The kid
// header is KeyIDPrefix plus the first 16 hex characters of the public key's
// SHA-256 (the registry default); SignWithKID carries a custom registered kid.
// Sign does not validate claims — iat/exp and scopes are the caller's policy.
func Sign(priv ed25519.PrivateKey, claims Claims) (string, error) {
	return SignWithKID(priv, "", claims)
}

// SignWithKID is Sign with an explicit kid; a blank kid derives the default.
func SignWithKID(priv ed25519.PrivateKey, kid string, claims Claims) (string, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return "", fmt.Errorf("%w: private key is %d bytes, want %d", ErrMalformed, len(priv), ed25519.PrivateKeySize)
	}
	kid = strings.TrimSpace(kid)
	if kid == "" {
		kid = deriveKeyID(priv.Public().(ed25519.PublicKey))
	}
	head, err := json.Marshal(header{Alg: Algorithm, Typ: Type, Kid: kid})
	if err != nil {
		return "", fmt.Errorf("clientjwt: marshal header: %w", err)
	}
	body, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("clientjwt: marshal claims: %w", err)
	}
	signing := b64(head) + "." + b64(body)
	return signing + "." + b64(ed25519.Sign(priv, []byte(signing))), nil
}

// KeyID returns the kid from a token's header for trust-list lookup. The value
// is untrusted until Verify succeeds; an absent kid returns "" and nil.
func KeyID(token string) (string, error) {
	parts, err := splitToken(token)
	if err != nil {
		return "", err
	}
	head, err := decodeHeader(parts[0])
	if err != nil {
		return "", err
	}
	return head.Kid, nil
}

// Verify checks a compact token and returns its claims. The order is fixed:
// key/options, segments, alg, signature, payload, claims, audience/node, time,
// scopes. A failure never returns claims: the caller must not act on unverified
// data, even when the payload parsed.
func Verify(pub ed25519.PublicKey, token string, opts VerifyOptions) (Claims, error) {
	if len(pub) != ed25519.PublicKeySize {
		return Claims{}, fmt.Errorf("%w: public key is %d bytes, want %d", ErrMalformed, len(pub), ed25519.PublicKeySize)
	}
	if err := opts.validate(); err != nil {
		return Claims{}, err
	}
	parts, err := splitToken(token)
	if err != nil {
		return Claims{}, err
	}
	head, err := decodeHeader(parts[0])
	if err != nil {
		return Claims{}, err
	}
	if head.Alg != Algorithm {
		return Claims{}, fmt.Errorf("%w: alg %q, want %q", ErrMalformed, head.Alg, Algorithm)
	}
	sig, err := decodeSignature(parts[2])
	if err != nil {
		return Claims{}, err
	}
	if !ed25519.Verify(pub, []byte(parts[0]+"."+parts[1]), sig) {
		return Claims{}, fmt.Errorf("%w: Ed25519 verification failed", ErrSignature)
	}
	var out Claims
	if err := decodeJSON(parts[1], &out); err != nil {
		return Claims{}, fmt.Errorf("%w: payload: %v", ErrMalformed, err)
	}
	if err := out.validate(opts); err != nil {
		return Claims{}, err
	}
	return out, nil
}

// HasReadScope reports whether scope is one a panel JWT may carry: *:read or a
// single <domain>:read. Writes, terminal and local-admin are refused.
func HasReadScope(scope string) bool {
	if scope == wildcardRead {
		return true
	}
	domain, ok := strings.CutSuffix(scope, readSuffix)
	if !ok || domain == "" {
		return false
	}
	return !strings.ContainsAny(domain, " \t\r\n:")
}

// IntersectScopes returns the scopes in both a and b, in a's then b's order,
// without duplicates; whitespace and empty entries are ignored. *:read on one
// side covers every read scope on the other, so both forms may appear.
func IntersectScopes(a, b []string) []string {
	wantB, wildcardB := scopeSet(b)
	wildcardA := false
	for _, scope := range a {
		if strings.TrimSpace(scope) == wildcardRead {
			wildcardA = true
			break
		}
	}
	var out []string
	seen := make(map[string]bool, len(a)+len(b))
	add := func(scope string) {
		if scope == "" || seen[scope] {
			return
		}
		seen[scope] = true
		out = append(out, scope)
	}
	for _, raw := range a {
		scope := strings.TrimSpace(raw)
		switch {
		case scope == "":
		case scope == wildcardRead:
			if wantB[scope] || wildcardB {
				add(scope)
			}
		case wantB[scope], wildcardB && HasReadScope(scope):
			add(scope)
		}
	}
	for _, raw := range b {
		scope := strings.TrimSpace(raw)
		if scope == "" || scope == wildcardRead || seen[scope] {
			continue
		}
		if wildcardA && HasReadScope(scope) {
			add(scope)
		}
	}
	return out
}

// validate checks the expectations before the token is parsed, so a caller
// cannot disable the node binding by leaving an option empty.
func (o VerifyOptions) validate() error {
	if strings.TrimSpace(o.Audience) == "" {
		return fmt.Errorf("%w: expected audience is empty", ErrAudience)
	}
	if strings.TrimSpace(o.NodeID) == "" {
		return fmt.Errorf("%w: expected node id is empty", ErrAudience)
	}
	if want := audiencePrefix + o.NodeID; o.Audience != want {
		return fmt.Errorf("%w: expected audience %q does not name node %q (want %q)", ErrAudience, o.Audience, o.NodeID, want)
	}
	if o.RequiredScope != "" && !HasReadScope(o.RequiredScope) {
		return fmt.Errorf("%w: required scope %q is not a read scope", ErrScope, o.RequiredScope)
	}
	return nil
}

func (c Claims) validate(opts VerifyOptions) error {
	if err := c.validateRequired(); err != nil {
		return err
	}
	if c.Audience != opts.Audience {
		return fmt.Errorf("%w: aud %q, want %q", ErrAudience, c.Audience, opts.Audience)
	}
	if c.NodeID != opts.NodeID {
		return fmt.Errorf("%w: node_id %q, want %q", ErrAudience, c.NodeID, opts.NodeID)
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	if err := c.validateTimes(now); err != nil {
		return err
	}
	return c.validateScopes(opts.RequiredScope)
}

func (c Claims) validateRequired() error {
	fields := [][2]string{{"iss", c.Issuer}, {"aud", c.Audience}, {"sub", c.Subject}, {"client_id", c.ClientID},
		{"role", c.Role}, {"node_id", c.NodeID}, {"jti", c.JTI}}
	for _, field := range fields {
		if strings.TrimSpace(field[1]) == "" {
			return fmt.Errorf("%w: %s is empty", ErrMalformed, field[0])
		}
	}
	if c.ExpiresAt <= 0 {
		return fmt.Errorf("%w: exp is missing", ErrMalformed)
	}
	if c.IssuedAt <= 0 {
		return fmt.Errorf("%w: iat is missing", ErrMalformed)
	}
	if c.NotBefore < 0 {
		return fmt.Errorf("%w: nbf is negative", ErrMalformed)
	}
	if len(c.Scopes) == 0 {
		return fmt.Errorf("%w: scopes is empty", ErrScope)
	}
	return nil
}

func (c Claims) validateTimes(now time.Time) error {
	exp := time.Unix(c.ExpiresAt, 0)
	if now.After(exp.Add(Skew)) {
		return fmt.Errorf("%w: expired at %s", ErrExpired, exp.UTC().Format(time.RFC3339))
	}
	iat := time.Unix(c.IssuedAt, 0)
	if iat.After(now.Add(Skew)) {
		return fmt.Errorf("%w: iat %s is in the future", ErrNotYetValid, iat.UTC().Format(time.RFC3339))
	}
	if c.NotBefore > 0 {
		nbf := time.Unix(c.NotBefore, 0)
		if nbf.After(now.Add(Skew)) {
			return fmt.Errorf("%w: nbf %s is in the future", ErrNotYetValid, nbf.UTC().Format(time.RFC3339))
		}
	}
	return nil
}

func (c Claims) validateScopes(required string) error {
	for _, scope := range c.Scopes {
		if !HasReadScope(scope) {
			return fmt.Errorf("%w: %q is not a read scope a panel JWT may carry", ErrScope, scope)
		}
	}
	if required != "" && !scopeCovered(c.Scopes, required) {
		return fmt.Errorf("%w: required scope %q is not granted", ErrScope, required)
	}
	return nil
}

func scopeCovered(scopes []string, required string) bool {
	for _, scope := range scopes {
		if scope == required || (scope == wildcardRead && HasReadScope(required)) {
			return true
		}
	}
	return false
}

func scopeSet(scopes []string) (map[string]bool, bool) {
	set := make(map[string]bool, len(scopes))
	wildcard := false
	for _, raw := range scopes {
		scope := strings.TrimSpace(raw)
		if scope == "" {
			continue
		}
		set[scope] = true
		if scope == wildcardRead {
			wildcard = true
		}
	}
	return set, wildcard
}

func deriveKeyID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return KeyIDPrefix + hex.EncodeToString(sum[:])[:keyIDHexChars]
}

func splitToken(token string) ([3]string, error) {
	var parts [3]string
	segments := strings.Split(token, ".")
	if len(segments) != 3 {
		return parts, fmt.Errorf("%w: got %d segments, want 3", ErrMalformed, len(segments))
	}
	for i, segment := range segments {
		if segment == "" {
			return parts, fmt.Errorf("%w: segment %d is empty", ErrMalformed, i)
		}
		if strings.ContainsRune(segment, '=') {
			return parts, fmt.Errorf("%w: segment %d is padded; compact JWT is unpadded base64url", ErrMalformed, i)
		}
		parts[i] = segment
	}
	return parts, nil
}

func decodeHeader(segment string) (header, error) {
	var head header
	if err := decodeJSON(segment, &head); err != nil {
		return head, fmt.Errorf("%w: header: %v", ErrMalformed, err)
	}
	return head, nil
}

func decodeSignature(segment string) ([]byte, error) {
	sig, err := base64.RawURLEncoding.DecodeString(segment)
	if err != nil {
		return nil, fmt.Errorf("%w: signature is not base64url: %v", ErrMalformed, err)
	}
	if len(sig) != ed25519.SignatureSize {
		return nil, fmt.Errorf("%w: signature is %d bytes, want %d", ErrMalformed, len(sig), ed25519.SignatureSize)
	}
	return sig, nil
}

func b64(raw []byte) string { return base64.RawURLEncoding.EncodeToString(raw) }

func decodeJSON(segment string, dst any) error {
	raw, err := base64.RawURLEncoding.DecodeString(segment)
	if err != nil {
		return fmt.Errorf("not base64url: %w", err)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("not JSON: %w", err)
	}
	return nil
}
