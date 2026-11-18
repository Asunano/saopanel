package nodehub

import (
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// TokenFileName is where the node token lives under the data dir. The path is
// on the non-grantable floor (01 §7.3), so no tool can read it back out.
const TokenFileName = "agent.token"

// LoadOrCreateToken returns the node token, generating one on first start.
//
// A missing token is not fatal — the panel still starts — but then no agent can
// connect, so the failure is logged loudly rather than silently ignored.
func LoadOrCreateToken(dataDir string, log *slog.Logger) string {
	if dataDir == "" {
		return ""
	}
	path := filepath.Join(dataDir, TokenFileName)
	if raw, err := os.ReadFile(path); err == nil {
		if tok := strings.TrimSpace(string(raw)); tok != "" {
			return tok
		}
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		log.Warn("cannot create data dir for agent token", "dir", dataDir, "err", err)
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
