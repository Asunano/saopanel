package auth

import (
	"net/url"
	"testing"
	"time"
)

// RFC 6238 Appendix B, six-digit truncation of the SHA-1 vectors. The secret
// is the ASCII string the RFC uses.
func TestHOTPMatchesRFC6238(t *testing.T) {
	secret := []byte("12345678901234567890")
	cases := []struct {
		unix int64
		want string
	}{
		{59, "287082"},
		{1111111109, "081804"},
		{1111111111, "050471"},
		{1234567890, "005924"},
		{2000000000, "279037"},
		{20000000000, "353130"},
	}
	for _, tc := range cases {
		step := uint64(tc.unix / int64(TOTPPeriod/time.Second))
		if got := hotp(secret, step); got != tc.want {
			t.Fatalf("hotp at %d = %s, want %s", tc.unix, got, tc.want)
		}
	}
}

func TestOTPAuthURIEncodesParameters(t *testing.T) {
	uri := otpauthURI(TOTPIssuer, "ad.min", "JBSWY3DPEHPK3PXP")
	u, err := url.Parse(uri)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if u.Scheme != "otpauth" || u.Host != "totp" {
		t.Fatalf("uri = %q", uri)
	}
	if u.Path != "/saopanel:ad.min" {
		t.Fatalf("path = %q", u.Path)
	}
	q := u.Query()
	if q.Get("secret") != "JBSWY3DPEHPK3PXP" ||
		q.Get("issuer") != "saopanel" ||
		q.Get("algorithm") != "SHA1" ||
		q.Get("digits") != "6" ||
		q.Get("period") != "30" {
		t.Fatalf("query = %v", q)
	}
}

func TestRecoveryCodeNormalizationAndHash(t *testing.T) {
	plain := "abcd-efgh-jkmn"
	normalized := normalizeRecoveryCode(" abcd efgh jkmn ")
	if normalized != "ABCDEFGHJKMN" {
		t.Fatalf("normalized = %q", normalized)
	}
	if hashRecoveryCode(plain) != hashRecoveryCode(normalized) {
		t.Fatal("display and compact forms must hash the same")
	}
	if normalizeRecoveryCode("IIII-IIII-IIII") != "" {
		t.Fatal("ambiguous characters must be rejected")
	}
	if hashRecoveryCode("ABCDEFGHJKMN") == hashRecoveryCode("ABCDEFGHJKMP") {
		t.Fatal("different recovery codes must hash differently")
	}
}
