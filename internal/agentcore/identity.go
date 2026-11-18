package agentcore

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The node identity is a random id persisted next to the agent's data. It is
// not a credential (the token is); it only lets the panel recognise a node
// across restarts.

// ensureNodeID loads or creates <dataDir>/agent.id. A read-only data dir is not
// fatal: the agent still works, it just gets a new identity per start.
func ensureNodeID(dir string, log *slog.Logger) string {
	if dir != "" {
		path := filepath.Join(dir, "agent.id")
		if raw, err := os.ReadFile(path); err == nil {
			if id := strings.TrimSpace(string(raw)); id != "" {
				return id
			}
		}
		if err := os.MkdirAll(dir, 0o700); err == nil {
			id := randomID()
			if err := os.WriteFile(path, []byte(id+"\n"), 0o600); err == nil {
				return id
			}
		}
		if log != nil {
			log.Warn("cannot persist node id, using a per-process one", "dir", dir)
		}
	}
	return randomID()
}

func randomID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}
