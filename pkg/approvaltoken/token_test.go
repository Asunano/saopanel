package approvaltoken

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// testKey gives every test its own pair; a shared key would let a tamper test
// accidentally verify.
func testKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return pub, priv
}

func validClaims(now time.Time) Claims {
	return Claims{
		Issuer:     "panel:node-1",
		Audience:   "agent:node-1",
		ClientID:   "local",
		ApprovalID: "a_123",
		Tool:       "files.write",
		ArgsHash:   ArgsHash("PUT", "/v1/files/content?path=/srv/a", []byte(`{"content":"x"}`)),
		NodeID:     "node-1",
		Actor:      "admin",
		Role:       "owner",
		Risk:       "write",
		IssuedAt:   now.Unix(),
		ExpiresAt:  now.Add(5 * time.Minute).Unix(),
		JTI:        "0123456789abcdef0123456789abcdef",
		Reason:     "deploy",
	}
}

func TestSignAndParseRoundTrip(t *testing.T) {
	pub, priv := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	want := validClaims(now)

	token, err := Sign(priv, "pk-abc", want)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token has %d segments, want 3", len(parts))
	}
	for i, p := range parts {
		if strings.Contains(p, "=") {
			t.Fatalf("segment %d has base64 padding: %q", i, p)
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
	if head.Alg != "EdDSA" || head.Typ != "JWT" || head.Kid != "pk-abc" {
		t.Fatalf("header = %+v, want alg=EdDSA typ=JWT kid=pk-abc", head)
	}

	got, err := ParseVerify(pub, token, now)
	if err != nil {
		t.Fatalf("ParseVerify: %v", err)
	}
	if got != want {
		t.Fatalf("claims = %+v, want %+v", got, want)
	}
}

// TestPayloadUsesShortClaimNames: a Go field name leaking into the payload
// would break every agent.
func TestPayloadUsesShortClaimNames(t *testing.T) {
	_, priv := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	token, err := Sign(priv, "pk-abc", validClaims(now))
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[1])
	if err != nil {
		t.Fatalf("payload is not base64url: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("payload is not JSON: %v", err)
	}
	for _, key := range []string{
		"iss", "aud", "client_id", "approval_id", "tool", "args_hash",
		"node_id", "actor", "role", "risk", "iat", "exp", "jti", "reason",
	} {
		if _, ok := payload[key]; !ok {
			t.Fatalf("payload is missing %q: %s", key, raw)
		}
	}
	for _, key := range []string{"Issuer", "IssuedAt", "ExpiresAt", "ClientID"} {
		if _, ok := payload[key]; ok {
			t.Fatalf("payload leaked Go field name %q: %s", key, raw)
		}
	}
}

func TestParseRejectsTamperedPayload(t *testing.T) {
	pub, priv := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	token, err := Sign(priv, "pk-abc", validClaims(now))
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	parts := strings.Split(token, ".")
	var c Claims
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("payload: %v", err)
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatalf("payload: %v", err)
	}
	c.Tool = "files.delete"
	edited, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	parts[1] = base64.RawURLEncoding.EncodeToString(edited)
	if _, err := ParseVerify(pub, strings.Join(parts, "."), now); !errors.Is(err, ErrSignature) {
		t.Fatalf("tampered payload error = %v, want ErrSignature", err)
	}
}

func TestParseRejectsTamperedSignature(t *testing.T) {
	pub, priv := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	token, err := Sign(priv, "pk-abc", validClaims(now))
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	parts := strings.Split(token, ".")
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatalf("signature: %v", err)
	}
	sig[0] ^= 0xff
	parts[2] = base64.RawURLEncoding.EncodeToString(sig)
	if _, err := ParseVerify(pub, strings.Join(parts, "."), now); !errors.Is(err, ErrSignature) {
		t.Fatalf("tampered signature error = %v, want ErrSignature", err)
	}
}

func TestParseRejectsWrongKey(t *testing.T) {
	pub, _ := testKey(t)
	_, other, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate other key: %v", err)
	}
	now := time.Unix(1_800_000_000, 0)
	token, err := Sign(other, "pk-other", validClaims(now))
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	if _, err := ParseVerify(pub, token, now); !errors.Is(err, ErrSignature) {
		t.Fatalf("wrong key error = %v, want ErrSignature", err)
	}
}

func TestParseRejectsMalformedTokens(t *testing.T) {
	pub, priv := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	good, err := Sign(priv, "pk-abc", validClaims(now))
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	parts := strings.Split(good, ".")
	for name, token := range map[string]string{
		"empty":         "",
		"one segment":   parts[0],
		"two segments":  parts[0] + "." + parts[1],
		"four segments": good + ".extra",
		"broken base64": "!!!." + parts[1] + "." + parts[2],
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseVerify(pub, token, now); !errors.Is(err, ErrInvalid) {
				t.Fatalf("error = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestParseRejectsWrongAlgorithm(t *testing.T) {
	pub, priv := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	token, err := Sign(priv, "pk-abc", validClaims(now))
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	parts := strings.Split(token, ".")
	head, err := json.Marshal(header{Alg: "none", Typ: "JWT", Kid: "pk-abc"})
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	parts[0] = base64.RawURLEncoding.EncodeToString(head)
	if _, err := ParseVerify(pub, strings.Join(parts, "."), now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("alg=none error = %v, want ErrInvalid", err)
	}
}

func TestExpiryAndSkew(t *testing.T) {
	pub, priv := testKey(t)
	now := time.Unix(1_800_000_000, 0)

	for name, tc := range map[string]struct {
		exp  int64
		want error
	}{
		"fresh":        {exp: now.Add(5 * time.Minute).Unix()},
		"at exp":       {exp: now.Unix()},
		"within skew":  {exp: now.Add(-30 * time.Second).Unix()},
		"past skew":    {exp: now.Add(-31 * time.Second).Unix(), want: ErrExpired},
		"long expired": {exp: now.Add(-time.Hour).Unix(), want: ErrExpired},
		"missing exp":  {exp: 0, want: ErrInvalid},
		"negative exp": {exp: -1, want: ErrInvalid},
	} {
		t.Run(name, func(t *testing.T) {
			c := validClaims(now)
			c.ExpiresAt = tc.exp
			token, err := Sign(priv, "pk-abc", c)
			if err != nil {
				t.Fatalf("Sign: %v", err)
			}
			_, err = ParseVerify(pub, token, now)
			if tc.want == nil {
				if err != nil {
					t.Fatalf("ParseVerify: %v", err)
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestIssuedAtCannotBeInTheFuture(t *testing.T) {
	pub, priv := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	for name, tc := range map[string]struct {
		iat  int64
		want error
	}{
		"now":         {iat: now.Unix()},
		"within skew": {iat: now.Add(30 * time.Second).Unix()},
		"past skew":   {iat: now.Add(31 * time.Second).Unix(), want: ErrInvalid},
		"missing iat": {iat: 0, want: ErrInvalid},
	} {
		t.Run(name, func(t *testing.T) {
			c := validClaims(now)
			c.IssuedAt = tc.iat
			token, err := Sign(priv, "pk-abc", c)
			if err != nil {
				t.Fatalf("Sign: %v", err)
			}
			_, err = ParseVerify(pub, token, now)
			if tc.want == nil {
				if err != nil {
					t.Fatalf("ParseVerify: %v", err)
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestParseRejectsMissingRequiredClaims(t *testing.T) {
	pub, priv := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	for name, clear := range map[string]func(*Claims){
		"iss":         func(c *Claims) { c.Issuer = "" },
		"aud":         func(c *Claims) { c.Audience = "" },
		"client_id":   func(c *Claims) { c.ClientID = "" },
		"approval_id": func(c *Claims) { c.ApprovalID = "" },
		"tool":        func(c *Claims) { c.Tool = "" },
		"args_hash":   func(c *Claims) { c.ArgsHash = "" },
		"node_id":     func(c *Claims) { c.NodeID = "" },
		"actor":       func(c *Claims) { c.Actor = "" },
		"risk":        func(c *Claims) { c.Risk = "" },
		"jti":         func(c *Claims) { c.JTI = "" },
	} {
		t.Run(name, func(t *testing.T) {
			c := validClaims(now)
			clear(&c)
			token, err := Sign(priv, "pk-abc", c)
			if err != nil {
				t.Fatalf("Sign: %v", err)
			}
			if _, err := ParseVerify(pub, token, now); !errors.Is(err, ErrInvalid) {
				t.Fatalf("error = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestSignRejectsEmptyKid(t *testing.T) {
	_, priv := testKey(t)
	if _, err := Sign(priv, "  ", validClaims(time.Now())); !errors.Is(err, ErrInvalid) {
		t.Fatalf("error = %v, want ErrInvalid", err)
	}
}

func TestArgsHashIsTheDocumentedCanonicalForm(t *testing.T) {
	body := []byte(`{"b":1,"a":2}`)
	method := "PUT"
	target := "/v1/files/content?path=/srv/a&force=1"
	want := sha256.Sum256([]byte(method + "\n" + target + "\n" + string(body)))
	if got, expect := ArgsHash(method, target, body), "sha256:"+hex.EncodeToString(want[:]); got != expect {
		t.Fatalf("ArgsHash = %q, want %q", got, expect)
	}
}

// TestArgsHashBindsRawBytes: the point of hashing raw bytes is that JSON
// whitespace and key order are part of the input, never normalised away.
func TestArgsHashBindsRawBytes(t *testing.T) {
	base := ArgsHash("PUT", "/v1/files/content", []byte(`{"a":1,"b":2}`))
	for name, other := range map[string]string{
		"whitespace": `{"a": 1, "b": 2}`,
		"key order":  `{"b":2,"a":1}`,
		"newline":    "{\"a\":1,\"b\":2}\n",
	} {
		if got := ArgsHash("PUT", "/v1/files/content", []byte(other)); got == base {
			t.Fatalf("%s: hash did not change (%s)", name, got)
		}
	}
	if got := ArgsHash("PUT", "/v1/files/content", nil); got == base {
		t.Fatalf("empty body hashed the same as a body: %s", got)
	}
	if !strings.HasPrefix(base, "sha256:") || len(base) != len("sha256:")+64 {
		t.Fatalf("ArgsHash = %q, want sha256:<64 hex>", base)
	}
}

// TestArgsHashKeepsPathWithQueryVerbatim: query order is the client's, not the
// hasher's; sorting it would make panel and agent disagree.
func TestArgsHashKeepsPathWithQueryVerbatim(t *testing.T) {
	a := ArgsHash("GET", "/v1/files?b=2&a=1", nil)
	b := ArgsHash("GET", "/v1/files?a=1&b=2", nil)
	if a == b {
		t.Fatal("query order was normalised; the hash must bind the request target as sent")
	}
	if ArgsHash("GET", "/v1/files", nil) == a {
		t.Fatal("path without query hashed the same as a path with query")
	}
}

func TestNewJTIIsRandomHex(t *testing.T) {
	seen := make(map[string]bool, 100)
	for i := 0; i < 100; i++ {
		jti, err := NewJTI()
		if err != nil {
			t.Fatalf("NewJTI: %v", err)
		}
		raw, err := hex.DecodeString(jti)
		if err != nil {
			t.Fatalf("jti %q is not hex: %v", jti, err)
		}
		if len(raw) != JTIBytes || len(jti) != 2*JTIBytes {
			t.Fatalf("jti %q is %d bytes, want %d", jti, len(raw), JTIBytes)
		}
		if seen[jti] {
			t.Fatalf("duplicate jti %q", jti)
		}
		seen[jti] = true
	}
	a, err := RandomJTI()
	if err != nil {
		t.Fatalf("RandomJTI: %v", err)
	}
	b, err := RandomJTI()
	if err != nil {
		t.Fatalf("RandomJTI: %v", err)
	}
	if a == b {
		t.Fatalf("RandomJTI returned %q twice", a)
	}
}
