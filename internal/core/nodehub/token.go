package nodehub

import (
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// LoadOrCreateToken returns the node token, generating one on first start.
//
// path is the token file, not a directory (internal/paths decides where it
// lives). It is on the non-grantable floor (01 §7.3), so no tool can read it
// back out.
//
// A missing token is not fatal — the panel still starts — but then no agent can
// connect, so the failure is logged loudly rather than silently ignored.
func LoadOrCreateToken(path string, log *slog.Logger) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	if raw, err := os.ReadFile(path); err == nil {
		if tok := strings.TrimSpace(string(raw)); tok != "" {
			return tok
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		log.Warn("cannot create dir for node token", "dir", filepath.Dir(path), "err", err)
		return ""
	}
	tok, err := newToken()
	if err != nil {
		log.Warn("cannot generate agent token", "err", err)
		return ""
	}
	if err := os.WriteFile(path, []byte(tok+"\n"), 0o600); err != nil {
		log.Warn("cannot persist agent token", "path", path, "err", err)
		return ""
	}
	log.Info("generated node token", "path", path)
	return tok
}

func newToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
