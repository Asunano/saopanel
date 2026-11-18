// Package gate implements the one-time entrance gate of 06 §3.2.1.
//
// The panel listens on a random high port and keeps a random ten-character
// path whose only job is to be hard to guess. Visiting that path once shows the
// login page; a correct login hands out two cookies (session + gate) and sends
// the browser to "/", where the whole panel lives. The path is not a prefix and
// never appears again: it is a door, not a directory.
//
// This is anti-scanning, not authentication. The password, the rate limiter and
// (later) 2FA are what actually protect the panel; the gate only keeps
// opportunistic scanners from finding it.
package gate

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"sync"
	"time"

	"saopanel/internal/config"
)

// Cookie is the gate cookie name. It is deliberately different from the
// session cookie: clearing one must not clear the other (06 §3.2.1).
const Cookie = "sp_gate"

// DefaultTTL is the gate lifetime when the config does not set one.
const DefaultTTL = 24 * time.Hour

// PathLen is the entrance length. Ten characters over a 57-symbol alphabet is
// ~58 bits: enough that scanning for it is hopeless, short enough to type.
const PathLen = 10

// alphabet excludes O/0/I/l/1 so a path read off a screen cannot be mistyped.
const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"

// ErrNoPath is returned when the gate is enabled without an entrance path.
var ErrNoPath = errors.New("entrance path is empty")

// Config is the persisted half of the gate.
type Config struct {
	Enabled bool
	Path    string
	Epoch   int
	TTL     time.Duration
	// File is the config.yaml to write back on reset. Empty means memory only
	// (tests, container without a writable config).
	File string
}

// State is the live gate. Every field can change at runtime through the
// settings API, so all reads take the lock: Reset is a security operation and
// must not race a request that is validating an old cookie.
type State struct {
	mu      sync.RWMutex
	enabled bool
	path    string
	epoch   int
	ttl     time.Duration
	file    string
	// now is injectable so the expiry tests do not sleep for hours.
	now func() time.Time
}

// New builds a gate from the loaded config. An epoch below 1 is normalized to
// 1: epoch 0 would make every cookie from a freshly installed panel look like
// a pre-reset one.
func New(c config.Config) (*State, error) {
	entrance := c.Security.Entrance
	ttl, err := ParseTTL(entrance.GateTTL)
	if err != nil {
		return nil, err
	}
	enabled := true
	if entrance.Enabled != nil {
		enabled = *entrance.Enabled
	}
	epoch := entrance.PathEpoch
	if epoch < 1 {
		epoch = 1
	}
	s := &State{
		enabled: enabled,
		path:    strings.Trim(entrance.Path, "/"),
		epoch:   epoch,
		ttl:     ttl,
		file:    c.Path,
		now:     time.Now,
	}
	if s.enabled && s.path == "" {
		return s, ErrNoPath
	}
	return s, nil
}

// Enabled reports whether the gate is on.
func (s *State) Enabled() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.enabled
}

// Path is the entrance segment, without slashes.
func (s *State) Path() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.path
}

// Epoch is the reset counter. It is persisted so a restart does not resurrect
// cookies issued before a reset.
func (s *State) Epoch() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.epoch
}

// TTL is the lifetime of a newly issued gate cookie.
func (s *State) TTL() time.Duration {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ttl
}

// Token returns a gate cookie value issued now, valid for the current TTL.
//
// The value carries its own issue time and lifetime instead of relying on the
// browser to drop the cookie: a cookie is a client-side hint, and an expired
// one replayed from curl must not open the door. The lifetime is inside the
// signed payload, so changing gate_ttl never shortens a cookie already handed
// out (06 §3.2.1: "改动只影响新下发的 Cookie").
func (s *State) Token() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.tokenAt(s.now())
}

func (s *State) tokenAt(now time.Time) string {
	return token(s.path, s.epoch, now.Unix(), int64(s.ttl.Seconds()))
}

// Valid reports whether v is an unexpired gate cookie for the current path and
// epoch. Constant time: a byte-by-byte compare leaks the prefix of a token.
//
// The signature is keyed by the entrance path, so a reset changes both the key
// and the message: a cookie from before the reset cannot even be verified,
// let alone accepted.
func (s *State) Valid(v string) bool {
	if v == "" {
		return false
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return false
	}
	issued, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return false
	}
	ttlSec, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || ttlSec <= 0 || ttlSec > int64(365*24*time.Hour/time.Second) {
		return false
	}

	s.mu.RLock()
	path, epoch, now := s.path, s.epoch, s.now()
	s.mu.RUnlock()

	want := sign(path, epoch, issued, ttlSec)
	if subtle.ConstantTimeCompare([]byte(parts[2]), []byte(want)) != 1 {
		return false
	}
	age := now.Sub(time.Unix(issued, 0))
	// A cookie from the future is either a clock jump or a forgery; both are
	// reasons to show the entrance again rather than trust it.
	return age >= -time.Minute && age <= time.Duration(ttlSec)*time.Second
}

// Reset rotates the entrance: a new random path, epoch+1, persisted. Every gate
// cookie issued before this call stops being valid; sessions are untouched.
//
// The new path is returned so the caller can set a fresh cookie for the admin
// who clicked the button — otherwise the click would immediately 404 the very
// page it was made from.
func (s *State) Reset() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	path, err := NewPath()
	if err != nil {
		return "", err
	}
	next := config.EntranceUpdate{
		Path:    path,
		Epoch:   s.epoch + 1,
		Enabled: s.enabled,
		TTL:     FormatTTL(s.ttl),
	}
	if s.file != "" {
		if err := config.SaveEntrance(s.file, next); err != nil {
			return "", err
		}
	}
	s.path, s.epoch = path, next.Epoch
	return path, nil
}

// SetEnabled turns the gate on or off and persists the choice.
func (s *State) SetEnabled(on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if on && s.path == "" {
		return ErrNoPath
	}
	if s.file != "" {
		if err := config.SaveEntrance(s.file, config.EntranceUpdate{
			Path: s.path, Epoch: s.epoch, Enabled: on, TTL: FormatTTL(s.ttl),
		}); err != nil {
			return err
		}
	}
	s.enabled = on
	return nil
}

// SetTTL changes the lifetime used for new cookies. Cookies already handed out
// keep their own expiry: changing the setting never shortens a live gate.
func (s *State) SetTTL(d time.Duration) error {
	if d <= 0 {
		return fmt.Errorf("gate_ttl must be positive")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file != "" {
		if err := config.SaveEntrance(s.file, config.EntranceUpdate{
			Path: s.path, Epoch: s.epoch, Enabled: s.enabled, TTL: FormatTTL(d),
		}); err != nil {
			return err
		}
	}
	s.ttl = d
	return nil
}

// NewPath returns a fresh entrance segment from crypto/rand.
func NewPath() (string, error) {
	out := make([]byte, PathLen)
	max := big.NewInt(int64(len(alphabet)))
	for i := range out {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		out[i] = alphabet[n.Int64()]
	}
	return string(out), nil
}

// token is "<issued>.<ttl>.<sig>", HMAC-SHA256 keyed by the entrance itself.
// No extra secret file is needed: an attacker who cannot guess the path cannot
// forge the cookie, and a reset changes both the key and the message.
func token(path string, epoch int, issued, ttlSec int64) string {
	return fmt.Sprintf("%d.%d.%s", issued, ttlSec, sign(path, epoch, issued, ttlSec))
}

func sign(path string, epoch int, issued, ttlSec int64) string {
	mac := hmac.New(sha256.New, []byte(path))
	fmt.Fprintf(mac, "sp_gate|%d|%s|%d|%d", epoch, path, issued, ttlSec)
	return hex.EncodeToString(mac.Sum(nil))[:32]
}

// ParseTTL accepts the values the settings page offers plus a plain Go
// duration, and treats "" as the default. "d" is supported because 7d/30d are
// the documented choices and time.ParseDuration stops at hours.
func ParseTTL(v string) (time.Duration, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return DefaultTTL, nil
	}
	if strings.HasSuffix(v, "d") {
		var days float64
		if _, err := fmt.Sscanf(v, "%fd", &days); err != nil || days <= 0 {
			return 0, fmt.Errorf("invalid gate_ttl %q", v)
		}
		return time.Duration(days * float64(24*time.Hour)), nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid gate_ttl %q (use 1h, 24h, 7d or 30d)", v)
	}
	return d, nil
}

// FormatTTL renders a duration the parser accepts, preferring days for the
// long choices so the config stays readable.
func FormatTTL(d time.Duration) string {
	if d%(24*time.Hour) == 0 && d >= 24*time.Hour {
		return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
	}
	return d.String()
}
