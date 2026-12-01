package auth

// RFC 6238 TOTP for panel accounts. The algorithm is fixed:
// HMAC-SHA1, six digits, a thirty-second period and a ±1 step window. The
// secret is 160 bits from crypto/rand and is only ever rendered as Base32 on
// the one setup response that shows it.

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	// TOTPIssuer is the issuer in the otpauth URI and the authenticator label.
	TOTPIssuer = "saopanel"
	// TOTPDigits and TOTPPeriod are part of the API contract.
	TOTPDigits = 6
	TOTPPeriod = 30 * time.Second
	// TOTPSkew is ±1 time step.
	TOTPSkew = 1

	recoveryCodeCount  = 10
	recoveryCodeLength = 12
	// recoveryAlphabet is Crockford-like: no I, L, O, 0 or 1. Its size is a
	// power of two, so a random byte masked with 31 selects a character with
	// no modulo bias.
	recoveryAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
)

var (
	// ErrTOTPUnavailable means the credential key was not loaded. The panel
	// fails closed rather than treating a broken key as "no second factor".
	ErrTOTPUnavailable = errors.New("auth: two-factor authentication is unavailable")
	// ErrTOTPAlreadyEnabled refuses a second setup without a disable first.
	ErrTOTPAlreadyEnabled = errors.New("auth: two-factor authentication is already enabled")
	// ErrTOTPNotEnabled is returned when disable is called on a disabled row.
	ErrTOTPNotEnabled = errors.New("auth: two-factor authentication is not enabled")
	// ErrTOTPSetupNotStarted means enable was called before setup.
	ErrTOTPSetupNotStarted = errors.New("auth: two-factor setup has not been started")
	// ErrInvalidSecondFactor covers a wrong, expired or replayed code. The
	// transport maps it to one generic answer; callers must not branch on it
	// to tell the user whether the password was right.
	ErrInvalidSecondFactor = errors.New("auth: invalid one-time code")
	// ErrTOTPKeyMissing means ciphertext exists but its key file is gone.
	ErrTOTPKeyMissing = errors.New("auth: the TOTP key file is missing; restore state/secrets/auth.key from a backup")
	// ErrTOTPKeyMismatch means the key file does not decrypt the stored secret.
	ErrTOTPKeyMismatch = errors.New("auth: the TOTP key does not match the stored secret")
)

// TOTPStatus is the safe read model. It never contains the secret.
type TOTPStatus struct {
	Enabled                bool  `json:"enabled"`
	EnabledAt              int64 `json:"enabled_at,omitempty"`
	Pending                bool  `json:"pending"`
	RecoveryCodesRemaining int   `json:"recovery_codes_remaining"`
}

// TOTPSetup is the one response that contains the Base32 secret.
type TOTPSetup struct {
	Secret     string `json:"secret"`
	OTPAuthURI string `json:"otpauth_uri"`
	Issuer     string `json:"issuer"`
	Account    string `json:"account"`
}

// TOTPEnableResult returns the recovery codes exactly once.
type TOTPEnableResult struct {
	Enabled       bool     `json:"enabled"`
	EnabledAt     int64    `json:"enabled_at"`
	RecoveryCodes []string `json:"recovery_codes"`
}

// generateTOTPSecret returns 20 random bytes as unpadded Base32.
func generateTOTPSecret() (string, error) {
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("auth: generate TOTP secret: %w", err)
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw), nil
}

func decodeTOTPSecret(secret string) ([]byte, error) {
	secret = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		return nil, fmt.Errorf("auth: decode TOTP secret: %w", err)
	}
	return raw, nil
}

// hotp computes one six-digit code. RFC 4226 dynamic truncation.
func hotp(secret []byte, counter uint64) string {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], counter)
	mac := hmac.New(sha1.New, secret)
	_, _ = mac.Write(buf[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := (uint32(sum[offset])&0x7f)<<24 |
		uint32(sum[offset+1])<<16 |
		uint32(sum[offset+2])<<8 |
		uint32(sum[offset+3])
	return fmt.Sprintf("%06d", value%1_000_000)
}

// verifyTOTP checks a code in the ±1 window and returns the matching step.
// Every candidate is compared with subtle.ConstantTimeCompare, so a wrong
// prefix costs the same as a wrong suffix.
func verifyTOTP(secret []byte, code string, now time.Time) (int64, bool) {
	code = strings.TrimSpace(code)
	if len(code) != TOTPDigits {
		return 0, false
	}
	step := now.Unix() / int64(TOTPPeriod/time.Second)
	matched := int64(-1)
	for delta := -TOTPSkew; delta <= TOTPSkew; delta++ {
		candidate := step + int64(delta)
		want := hotp(secret, uint64(candidate))
		if subtle.ConstantTimeCompare([]byte(code), []byte(want)) == 1 {
			matched = candidate
		}
	}
	return matched, matched >= 0
}

// otpauthURI builds the Key Uri Format string an authenticator app imports.
func otpauthURI(issuer, account, secret string) string {
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", fmt.Sprintf("%d", TOTPDigits))
	q.Set("period", fmt.Sprintf("%d", int(TOTPPeriod/time.Second)))
	u := url.URL{
		Scheme:   "otpauth",
		Host:     "totp",
		Path:     "/" + issuer + ":" + account,
		RawQuery: q.Encode(),
	}
	return u.String()
}

// generateRecoveryCodes returns ten display codes and their stored hashes.
func generateRecoveryCodes() ([]string, []string, error) {
	raw := make([]byte, recoveryCodeCount*recoveryCodeLength)
	if _, err := rand.Read(raw); err != nil {
		return nil, nil, fmt.Errorf("auth: generate recovery codes: %w", err)
	}
	codes := make([]string, 0, recoveryCodeCount)
	hashes := make([]string, 0, recoveryCodeCount)
	for i := 0; i < recoveryCodeCount; i++ {
		var b strings.Builder
		for j := 0; j < recoveryCodeLength; j++ {
			if j > 0 && j%4 == 0 {
				b.WriteByte('-')
			}
			b.WriteByte(recoveryAlphabet[raw[i*recoveryCodeLength+j]&31])
		}
		code := b.String()
		codes = append(codes, code)
		hashes = append(hashes, hashRecoveryCode(code))
	}
	return codes, hashes, nil
}

// normalizeRecoveryCode accepts the display form and the compact form.
func normalizeRecoveryCode(code string) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	code = strings.ReplaceAll(code, "-", "")
	code = strings.ReplaceAll(code, " ", "")
	if len(code) != recoveryCodeLength {
		return ""
	}
	for i := 0; i < len(code); i++ {
		if !strings.ContainsRune(recoveryAlphabet, rune(code[i])) {
			return ""
		}
	}
	return code
}

// hashRecoveryCode stores a high-entropy one-time value. The code carries 60
// bits from crypto/rand, so SHA-256 is enough and avoids ten argon2 passes on
// every login attempt.
func hashRecoveryCode(code string) string {
	normalized := normalizeRecoveryCode(code)
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:])
}
