package gate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/config"
)

func TestGateNewPathShape(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		p, err := NewPath()
		if err != nil {
			t.Fatalf("NewPath: %v", err)
		}
		if len(p) != PathLen {
			t.Fatalf("len(%q) = %d, want %d", p, len(p), PathLen)
		}
		for _, r := range p {
			if !strings.ContainsRune(alphabet, r) {
				t.Fatalf("%q contains %q, outside the alphabet", p, r)
			}
			if strings.ContainsRune("O0Il1", r) {
				t.Fatalf("%q contains ambiguous %q", p, r)
			}
		}
		if seen[p] {
			t.Fatalf("duplicate path %q: crypto/rand is not being used", p)
		}
		seen[p] = true
	}
}

func newTestGate(t *testing.T, path string) *State {
	t.Helper()
	on := true
	s, err := New(config.Config{Security: config.Security{Entrance: config.Entrance{Path: path, Enabled: &on}}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

func TestGateTokenValidAndResetInvalidates(t *testing.T) {
	s := newTestGate(t, "AbCdEfGhJk")
	old := s.Token()
	if !s.Valid(old) {
		t.Fatal("fresh token does not validate")
	}
	if s.Valid(old+"x") || s.Valid("") || s.Valid("deadbeef") {
		t.Fatal("forged token accepted")
	}

	if _, err := s.Reset(); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	if s.Valid(old) {
		t.Fatal("gate cookie survived a reset")
	}
	if s.Epoch() != 2 {
		t.Fatalf("epoch = %d, want 2", s.Epoch())
	}
	if !s.Valid(s.Token()) {
		t.Fatal("new token does not validate")
	}
}

// TestTokenExpires pins the server-side lifetime: a cookie replayed after its
// TTL must not open the door, whatever the browser was told. Without this the
// only thing enforcing gate_ttl would be the client.
func TestGateTokenExpires(t *testing.T) {
	s := newTestGate(t, "AbCdEfGhJk")
	now := time.Now()
	s.now = func() time.Time { return now }

	tok := s.Token()
	if !s.Valid(tok) {
		t.Fatal("fresh token does not validate")
	}
	now = now.Add(23 * time.Hour)
	if !s.Valid(tok) {
		t.Fatal("token expired before its TTL")
	}
	now = now.Add(2 * time.Hour)
	if s.Valid(tok) {
		t.Fatal("token still valid after 25h with a 24h TTL")
	}

	// A clock that jumped backwards must not turn an old cookie into a fresh
	// one: issued-in-the-future is rejected.
	now = now.Add(-48 * time.Hour)
	if s.Valid(tok) {
		t.Fatal("token from the future accepted")
	}
}

// TestTTLChangeOnlyAffectsNewCookies is the documented behaviour of the
// settings page: shortening gate_ttl must not log out a device that is already
// inside.
func TestGateTTLChangeOnlyAffectsNewCookies(t *testing.T) {
	s := newTestGate(t, "AbCdEfGhJk")
	now := time.Now()
	s.now = func() time.Time { return now }
	old := s.Token()

	if err := s.SetTTL(90 * time.Second); err != nil {
		t.Fatalf("SetTTL: %v", err)
	}
	now = now.Add(2 * time.Minute)
	if !s.Valid(old) {
		t.Fatal("an already-issued cookie was shortened by SetTTL")
	}
	fresh := s.Token()
	now = now.Add(2 * time.Minute)
	if s.Valid(fresh) {
		t.Fatal("a cookie issued under the new TTL outlived it")
	}
}

func TestGateResetPersistsKeepsComments(t *testing.T) {
	file := writeHandwrittenConfig(t)
	s := gateForFile(t, file)

	path, err := s.Reset()
	if err != nil {
		t.Fatalf("Reset: %v", err)
	}
	if path == "OldEntranc" {
		t.Fatal("reset kept the old path")
	}
	assertConfigPreserved(t, file)
	if !strings.Contains(readFile(t, file), "path: "+path) {
		t.Fatalf("new path not persisted:\n%s", readFile(t, file))
	}
	assertConfigReloads(t, file, path)
}

// writeHandwrittenConfig is a file the panel did not create: an operator
// comment, an unrelated key and the M0-6b flat entrance keys.
func writeHandwrittenConfig(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "config.yaml")
	body := `# written by hand, keep me
data_dir: "/var/lib/saopanel"
http:
  port: 28471
  path: "OldEntranc"
security:
  gate_ttl: 24h
  path_epoch: 3
`
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

func gateForFile(t *testing.T, file string) *State {
	t.Helper()
	on := true
	s, err := New(config.Config{
		Path: file,
		Security: config.Security{Entrance: config.Entrance{
			Path: "OldEntranc", Enabled: &on, PathEpoch: 3, GateTTL: "24h",
		}},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

func assertConfigPreserved(t *testing.T, file string) {
	t.Helper()
	raw := readFile(t, file)
	if !strings.Contains(raw, "# written by hand, keep me") {
		t.Fatalf("comment lost:\n%s", raw)
	}
	if !strings.Contains(raw, `data_dir: "/var/lib/saopanel"`) {
		t.Fatalf("unrelated key lost:\n%s", raw)
	}
	if strings.Contains(raw, "path: \"OldEntranc\"") {
		t.Fatalf("legacy http.path was not removed:\n%s", raw)
	}
}

func assertConfigReloads(t *testing.T, file, path string) {
	t.Helper()
	cfg, err := config.Load(file)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Security.Entrance.Path != path || cfg.Security.Entrance.PathEpoch != 4 {
		t.Fatalf("reload = %q/%d, want %q/4",
			cfg.Security.Entrance.Path, cfg.Security.Entrance.PathEpoch, path)
	}
	if cfg.HTTP.Port != 28471 {
		t.Fatalf("port = %d, want 28471", cfg.HTTP.Port)
	}
	if cfg.DataDir != "/var/lib/saopanel" {
		t.Fatalf("data_dir = %q", cfg.DataDir)
	}
	if cfg.HasLegacyEntrance() {
		t.Fatal("legacy keys survived the write")
	}
}

func readFile(t *testing.T, file string) string {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestGateEnabledPersisted(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(file, []byte("http:\n  path: \"AbCdEfGhJk\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newTestGate(t, "AbCdEfGhJk")
	s.file = file

	if err := s.SetEnabled(false); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	if s.Enabled() {
		t.Fatal("gate still enabled in memory")
	}
	cfg, err := config.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Security.Entrance.Enabled == nil || *cfg.Security.Entrance.Enabled {
		t.Fatalf("enabled not persisted: %v", cfg.Security.Entrance.Enabled)
	}
	if cfg.Security.Entrance.GateTTL != "1d" {
		t.Fatalf("gate_ttl = %q, want 1d", cfg.Security.Entrance.GateTTL)
	}
}

func TestGateSetEnabledRefusesEmptyPath(t *testing.T) {
	off := false
	s, err := New(config.Config{Security: config.Security{Entrance: config.Entrance{Enabled: &off}}})
	if err != nil {
		t.Fatalf("New with gate off should not need a path: %v", err)
	}
	if err := s.SetEnabled(true); err == nil {
		t.Fatal("enabling without an entrance path must fail")
	}
}

func TestGateNewRequiresPathWhenEnabled(t *testing.T) {
	on := true
	if _, err := New(config.Config{Security: config.Security{Entrance: config.Entrance{Enabled: &on}}}); err != ErrNoPath {
		t.Fatalf("err = %v, want ErrNoPath", err)
	}
}

func TestGateTTL(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want time.Duration
	}{
		{"", 24 * time.Hour},
		{"1h", time.Hour},
		{"24h", 24 * time.Hour},
		{"7d", 7 * 24 * time.Hour},
		{"30d", 30 * 24 * time.Hour},
		{"90s", 90 * time.Second},
	} {
		got, err := ParseTTL(tc.in)
		if err != nil {
			t.Fatalf("ParseTTL(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("ParseTTL(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
	for _, bad := range []string{"0", "-1h", "abc", "7x", "0d"} {
		if _, err := ParseTTL(bad); err == nil {
			t.Fatalf("ParseTTL(%q) accepted garbage", bad)
		}
	}
	if FormatTTL(7*24*time.Hour) != "7d" {
		t.Fatalf("FormatTTL(7d) = %q", FormatTTL(7*24*time.Hour))
	}
	if FormatTTL(90*time.Second) != "1m30s" {
		t.Fatalf("FormatTTL(90s) = %q", FormatTTL(90*time.Second))
	}
}
