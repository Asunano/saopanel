package clientjwt

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func testKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return pub, priv
}

func claimsAt(now time.Time) Claims {
	return Claims{
		Issuer:        "panel-1",
		Audience:      "agent:node-1",
		Subject:       "alice",
		ClientID:      "pc_a",
		Role:          "viewer",
		Scopes:        []string{"*:read", "events:read", "jobs:read"},
		NodeID:        "node-1",
		IssuedAt:      now.Unix(),
		ExpiresAt:     now.Add(5 * time.Minute).Unix(),
		JTI:           "0123456789abcdef0123456789abcdef",
		ClientVersion: "0.2.0",
	}
}

func optsAt(now time.Time) VerifyOptions {
	return VerifyOptions{Now: now, Audience: "agent:node-1", NodeID: "node-1"}
}

func mustSign(t *testing.T, priv ed25519.PrivateKey, c Claims) string {
	t.Helper()
	token, err := Sign(priv, c)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	return token
}

func TestSignVerifyRoundTrip(t *testing.T) {
	pub, priv := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	want := claimsAt(now)
	token := mustSign(t, priv, want)

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token has %d segments, want 3", len(parts))
	}
	for i, part := range parts {
		if part == "" || strings.Contains(part, "=") {
			t.Fatalf("segment %d is empty or padded: %q", i, part)
		}
	}
	var head header
	rawHead, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatalf("header is not base64url: %v", err)
	}
	if err := json.Unmarshal(rawHead, &head); err != nil {
		t.Fatalf("header is not JSON: %v", err)
	}
	sum := sha256.Sum256(pub)
	wantKID := KeyIDPrefix + hex.EncodeToString(sum[:])[:keyIDHexChars]
	if head.Alg != Algorithm || head.Typ != Type || head.Kid != wantKID {
		t.Fatalf("header = %+v, want alg=%s typ=%s kid=%s", head, Algorithm, Type, wantKID)
	}
	if kid, err := KeyID(token); err != nil || kid != wantKID {
		t.Fatalf("KeyID = %q, %v; want %q", kid, err, wantKID)
	}
	got, err := Verify(pub, token, optsAt(now))
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("claims = %+v, want %+v", got, want)
	}

	var payload map[string]any
	rawBody, _ := base64.RawURLEncoding.DecodeString(parts[1])
	if err := json.Unmarshal(rawBody, &payload); err != nil {
		t.Fatalf("payload is not JSON: %v", err)
	}
	if payload["iss"] == nil || payload["client_id"] == nil || payload["node_id"] == nil || payload["scopes"] == nil || payload["Issuer"] != nil {
		t.Fatalf("payload claims do not use the documented wire names: %s", rawBody)
	}
}

func TestSignWithCustomKID(t *testing.T) {
	pub, priv := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	token, err := SignWithKID(priv, " pk_custom ", claimsAt(now))
	if err != nil {
		t.Fatalf("SignWithKID: %v", err)
	}
	if kid, err := KeyID(token); err != nil || kid != "pk_custom" {
		t.Fatalf("KeyID = %q, %v; want pk_custom", kid, err)
	}
	if _, err := Verify(pub, token, optsAt(now)); err != nil {
		t.Fatalf("Verify: %v", err)
	}
}

func TestVerifyRejectsMalformedTokens(t *testing.T) {
	pub, priv := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	if _, err := Sign(ed25519.PrivateKey{1, 2, 3}, claimsAt(now)); !errors.Is(err, ErrMalformed) {
		t.Fatalf("short private key error = %v, want ErrMalformed", err)
	}
	good := mustSign(t, priv, claimsAt(now))
	if _, err := Verify(ed25519.PublicKey{1, 2, 3}, good, optsAt(now)); !errors.Is(err, ErrMalformed) {
		t.Fatalf("short public key error = %v, want ErrMalformed", err)
	}
	parts := strings.Split(good, ".")
	head, err := json.Marshal(header{Alg: Algorithm, Typ: Type, Kid: "pk_test"})
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	badPayloadSigning := b64(head) + "." + b64([]byte("{"))
	badPayload := badPayloadSigning + "." + b64(ed25519.Sign(priv, []byte(badPayloadSigning)))
	for name, token := range map[string]string{
		"empty":                "",
		"one segment":          parts[0],
		"two segments":         parts[0] + "." + parts[1],
		"four segments":        good + ".extra",
		"empty segment":        parts[0] + ".." + parts[2],
		"padded segment":       parts[0] + "=." + parts[1] + "." + parts[2],
		"bad header base64":    "!!!." + parts[1] + "." + parts[2],
		"bad header json":      b64([]byte("not json")) + "." + parts[1] + "." + parts[2],
		"bad signature base64": parts[0] + "." + parts[1] + ".!!!",
		"short signature":      parts[0] + "." + parts[1] + ".AA",
		"bad payload json":     badPayload,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Verify(pub, token, optsAt(now)); !errors.Is(err, ErrMalformed) {
				t.Fatalf("error = %v, want ErrMalformed", err)
			}
		})
	}
}

func TestVerifyRejectsWrongAlgorithm(t *testing.T) {
	pub, _ := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	payload, err := json.Marshal(claimsAt(now))
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	for _, alg := range []string{"none", "HS256", "Ed25519"} {
		head, err := json.Marshal(header{Alg: alg, Typ: Type, Kid: "pk_test"})
		if err != nil {
			t.Fatalf("marshal header: %v", err)
		}
		signing := b64(head) + "." + b64(payload)
		sig := []byte("not-a-signature")
		if alg == "HS256" {
			mac := hmac.New(sha256.New, pub)
			mac.Write([]byte(signing))
			sig = mac.Sum(nil)
		}
		token := signing + "." + b64(sig)
		if _, err := Verify(pub, token, optsAt(now)); !errors.Is(err, ErrMalformed) {
			t.Fatalf("%s: error = %v, want ErrMalformed", alg, err)
		}
	}
}

func TestVerifyTimeWindow(t *testing.T) {
	pub, priv := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	cases := []struct {
		name     string
		exp, iat int64
		nbf      int64
		want     error
	}{
		{"fresh", now.Add(5 * time.Minute).Unix(), now.Unix(), 0, nil},
		{"exp at skew edge", now.Add(-Skew).Unix(), now.Unix(), 0, nil},
		{"exp past skew", now.Add(-Skew - time.Second).Unix(), now.Unix(), 0, ErrExpired},
		{"iat at skew edge", now.Add(5 * time.Minute).Unix(), now.Add(Skew).Unix(), 0, nil},
		{"iat in future", now.Add(5 * time.Minute).Unix(), now.Add(Skew + time.Second).Unix(), 0, ErrNotYetValid},
		{"nbf at skew edge", now.Add(5 * time.Minute).Unix(), now.Unix(), now.Add(Skew).Unix(), nil},
		{"nbf in future", now.Add(5 * time.Minute).Unix(), now.Unix(), now.Add(Skew + time.Second).Unix(), ErrNotYetValid},
		{"missing exp", 0, now.Unix(), 0, ErrMalformed},
		{"missing iat", now.Add(5 * time.Minute).Unix(), 0, 0, ErrMalformed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := claimsAt(now)
			c.ExpiresAt, c.IssuedAt, c.NotBefore = tc.exp, tc.iat, tc.nbf
			_, err := Verify(pub, mustSign(t, priv, c), optsAt(now))
			if tc.want == nil {
				if err != nil {
					t.Fatalf("Verify: %v", err)
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestVerifyAudienceAndNode(t *testing.T) {
	pub, priv := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	cases := []struct {
		name string
		aud  string
		node string
		opts VerifyOptions
		want error
	}{
		{"match", "", "", optsAt(now), nil},
		{"wrong aud", "agent:node-2", "", optsAt(now), ErrAudience},
		{"wrong node", "", "node-2", optsAt(now), ErrAudience},
		{"empty expected aud", "", "", VerifyOptions{Now: now, NodeID: "node-1"}, ErrAudience},
		{"empty expected node", "", "", VerifyOptions{Now: now, Audience: "agent:node-1"}, ErrAudience},
		{"expectation does not name node", "", "", VerifyOptions{Now: now, Audience: "agent:node-2", NodeID: "node-1"}, ErrAudience},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := claimsAt(now)
			if tc.aud != "" {
				c.Audience = tc.aud
			}
			if tc.node != "" {
				c.NodeID = tc.node
			}
			got, err := Verify(pub, mustSign(t, priv, c), tc.opts)
			if tc.want == nil {
				if err != nil {
					t.Fatalf("Verify: %v", err)
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if !reflect.DeepEqual(got, Claims{}) {
				t.Fatalf("claims returned on failed verification: %+v", got)
			}
		})
	}
}

func TestVerifyScopes(t *testing.T) {
	pub, priv := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	cases := []struct {
		name     string
		scopes   []string
		required string
		want     error
	}{
		{"wildcard read", []string{"*:read"}, "", nil},
		{"domain reads", []string{"sites:read", "events:read", "jobs:read"}, "", nil},
		{"write scope", []string{"sites:read", "sites:write"}, "", ErrScope},
		{"wildcard write", []string{"*:write"}, "", ErrScope},
		{"terminal", []string{"terminal"}, "", ErrScope},
		{"local admin", []string{"local-admin"}, "", ErrScope},
		{"empty list", nil, "", ErrScope},
		{"blank scope", []string{""}, "", ErrScope},
		{"unqualified read", []string{"read"}, "", ErrScope},
		{"extra colon", []string{"sites:read:extra"}, "", ErrScope},
		{"padded scope", []string{" sites:read"}, "", ErrScope},
		{"required via wildcard", []string{"*:read"}, "sites:read", nil},
		{"required exact", []string{"sites:read"}, "sites:read", nil},
		{"required missing", []string{"sites:read"}, "events:read", ErrScope},
		{"required write", []string{"*:read"}, "sites:write", ErrScope},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := claimsAt(now)
			c.Scopes = tc.scopes
			opts := optsAt(now)
			opts.RequiredScope = tc.required
			_, err := Verify(pub, mustSign(t, priv, c), opts)
			if tc.want == nil {
				if err != nil {
					t.Fatalf("Verify: %v", err)
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestVerifyRejectsBadSignatures(t *testing.T) {
	pub, priv := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	_, other := testKey(t)
	good := mustSign(t, priv, claimsAt(now))
	parts := strings.Split(good, ".")

	edited := claimsAt(now)
	edited.ClientID = "pc_evil"
	body, err := json.Marshal(edited)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	badPayload := parts[0] + "." + b64(body) + "." + parts[2]

	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatalf("decode signature: %v", err)
	}
	sig[len(sig)-1] ^= 0xff
	badSignature := parts[0] + "." + parts[1] + "." + b64(sig)

	for name, token := range map[string]string{
		"other key":          mustSign(t, other, claimsAt(now)),
		"tampered payload":   badPayload,
		"tampered signature": badSignature,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Verify(pub, token, optsAt(now)); !errors.Is(err, ErrSignature) {
				t.Fatalf("error = %v, want ErrSignature", err)
			}
		})
	}
}

func TestVerifyRejectsMissingClaims(t *testing.T) {
	pub, priv := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	for name, clear := range map[string]func(*Claims){
		"iss":       func(c *Claims) { c.Issuer = "" },
		"aud":       func(c *Claims) { c.Audience = "" },
		"sub":       func(c *Claims) { c.Subject = "" },
		"client_id": func(c *Claims) { c.ClientID = "" },
		"role":      func(c *Claims) { c.Role = "" },
		"node_id":   func(c *Claims) { c.NodeID = "" },
		"jti":       func(c *Claims) { c.JTI = "" },
	} {
		t.Run(name, func(t *testing.T) {
			c := claimsAt(now)
			clear(&c)
			if _, err := Verify(pub, mustSign(t, priv, c), optsAt(now)); !errors.Is(err, ErrMalformed) {
				t.Fatalf("error = %v, want ErrMalformed", err)
			}
		})
	}
}

func TestIntersectScopes(t *testing.T) {
	cases := []struct {
		name string
		a, b []string
		want []string
	}{
		{"exact", []string{"sites:read", "jobs:read"}, []string{"jobs:read", "events:read"}, []string{"jobs:read"}},
		{"wildcard covers a", []string{"*:read"}, []string{"events:read", "jobs:read"}, []string{"events:read", "jobs:read"}},
		{"wildcard covers b", []string{"events:read"}, []string{"*:read", "jobs:read"}, []string{"events:read"}},
		{"both wildcard", []string{"*:read", "events:read"}, []string{"*:read"}, []string{"*:read", "events:read"}},
		{"wildcard is read only", []string{"*:read"}, []string{"*:write"}, nil},
		{"dedupe and trim", []string{" sites:read ", "", "sites:read"}, []string{"sites:read"}, []string{"sites:read"}},
		{"empty", nil, []string{"sites:read"}, nil},
	}
	for _, tc := range cases {
		if got := IntersectScopes(tc.a, tc.b); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: IntersectScopes = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestHasReadScope(t *testing.T) {
	for _, scope := range []string{"*:read", "sites:read", "events:read", "jobs:read", "audit:read"} {
		if !HasReadScope(scope) {
			t.Errorf("%q was not accepted as a read scope", scope)
		}
	}
	for _, scope := range []string{"", "read", "*:write", "sites:write", "terminal", "local-admin", ":read", "sites:read:extra", " sites:read", "sites:READ"} {
		if HasReadScope(scope) {
			t.Errorf("%q was accepted as a read scope", scope)
		}
	}
}
