package update

// Ed25519 verification for versions.json. The key and signature encodings match
// scripts/sign-release.sh and scripts/verify-release.sh: the public key may be
// raw 32-byte base64, SPKI DER base64 or PEM, and the signature is one-line
// base64 of the raw 64-byte Ed25519 signature.

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"strings"
)

// ParsePublicKey decodes the configured release key.
func ParsePublicKey(raw string) (ed25519.PublicKey, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("update public key is empty")
	}
	if block, _ := pem.Decode([]byte(raw)); block != nil {
		return parseSPKI(block.Bytes)
	}
	compact := strings.Join(strings.Fields(raw), "")
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
		decoded, err := enc.DecodeString(compact)
		if err != nil {
			continue
		}
		if len(decoded) == ed25519.PublicKeySize {
			return ed25519.PublicKey(decoded), nil
		}
		if key, err := parseSPKI(decoded); err == nil {
			return key, nil
		}
		if block, _ := pem.Decode(decoded); block != nil {
			if key, err := parseSPKI(block.Bytes); err == nil {
				return key, nil
			}
		}
	}
	return nil, fmt.Errorf("update public key is not raw Ed25519, SPKI DER or PEM")
}

func parseSPKI(der []byte) (ed25519.PublicKey, error) {
	key, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, err
	}
	pub, ok := key.(ed25519.PublicKey)
	if !ok {
		return nil, fmt.Errorf("public key is not Ed25519")
	}
	return pub, nil
}

// VerifyDetached checks data against a base64 detached signature.
func VerifyDetached(pub ed25519.PublicKey, data []byte, signature string) error {
	compact := strings.Join(strings.Fields(signature), "")
	sig, err := base64.StdEncoding.DecodeString(compact)
	if err != nil {
		return fmt.Errorf("signature is not valid base64")
	}
	if len(sig) != ed25519.SignatureSize {
		return fmt.Errorf("signature is not 64 bytes")
	}
	if !ed25519.Verify(pub, data, sig) {
		return fmt.Errorf("versions.json signature does not match the pinned public key")
	}
	return nil
}
