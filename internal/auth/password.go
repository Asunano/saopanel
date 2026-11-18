package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Argon2id parameters. 32MiB / 2 passes / 1 lane is the compromise for a 1C1G
// box: ~40ms per verification on one core, and it fits next to SQLite without
// triggering the OOM killer. They are encoded in the hash, so raising them
// later does not invalidate existing passwords.
const (
	argonMemory  = 32 * 1024 // KiB
	argonTime    = 2
	argonThreads = 1
	argonKeyLen  = 32
	argonSaltLen = 16
)

// HashPassword returns the encoded argon2id hash.
func HashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	// Argon2 is memory-hard by design: one verification fills a 32MiB buffer.
	// Hand that arena back immediately instead of letting it sit in RSS until
	// the next heap goal — on a 1C1G box it is the single largest transient the
	// panel ever allocates, and logins are rare. Not a timer, not a heartbeat:
	// one collection per credential operation.
	defer debug.FreeOSMemory()
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

// verifyPassword compares password against an encoded hash.
func verifyPassword(password, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("auth: unsupported hash format")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil {
		return false, err
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false, err
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, err
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, err
	}
	got := argon2.IDKey([]byte(password), salt, t, m, p, uint32(len(want)))
	defer debug.FreeOSMemory()
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// dummyHash keeps the "user does not exist" path as slow as a real check.
// Generated once at init with a fixed salt; the password it encodes is random
// and thrown away.
var dummyHash = func() string {
	salt := []byte("saopanel-timing-")
	key := argon2.IDKey([]byte("not-a-real-password"), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key))
}()
