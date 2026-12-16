package api

// Audit for the BFF's byte-for-byte node terminal. The proxy never parses a
// frame, so it can only record who opened which node terminal, when it ended
// and how long it lived. The agent's session id is not on the wire; this
// bridge allocates its own opaque id so the open and close rows still join.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"time"

	"saopanel/internal/core/audit"
)

const (
	terminalAuditModule = "terminal"
	// terminalAuditTarget is the only target this bridge can open. A container
	// session goes through the terminal module, which audits its own target.
	terminalAuditTarget = "host"
)

type terminalProxyMeta struct {
	node    string
	session string
	user    string
	target  string
	remote  string
	started time.Time
}

func newTerminalProxyMeta(node string, r *http.Request, remote string) terminalProxyMeta {
	return terminalProxyMeta{
		node: node, session: newTerminalProxySessionID(), user: agentWriteActor(r),
		target: terminalAuditTarget, remote: remote, started: time.Now(),
	}
}

func newTerminalProxySessionID() string {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err == nil {
		return "bff_" + hex.EncodeToString(raw[:])
	}
	return fmt.Sprintf("bff_%d", time.Now().UnixNano())
}

func (o Options) auditTerminalOpen(meta terminalProxyMeta) {
	audit.Emit(context.Background(), audit.Event{
		Event: "terminal.open", Module: terminalAuditModule, Actor: meta.user,
		Extra: map[string]any{
			"node": meta.node, "target": meta.target, "user": meta.user,
			"session": meta.session, "remote": meta.remote,
		},
	})
}

func (o Options) auditTerminalClose(meta terminalProxyMeta, reason string) {
	audit.Emit(context.Background(), audit.Event{
		Event: "terminal.close", Module: terminalAuditModule, Actor: meta.user,
		Extra: map[string]any{
			"node": meta.node, "target": meta.target, "user": meta.user,
			"session": meta.session, "remote": meta.remote, "reason": reason,
			"duration_ms": time.Since(meta.started).Milliseconds(),
		},
	})
}
