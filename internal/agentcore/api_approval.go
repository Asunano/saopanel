package agentcore

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"saopanel/internal/core/store"
	"saopanel/internal/paths"
	"saopanel/pkg/approvaltoken"
)

// The approval gate (docs/design/agent-api.md §4). Every write carries an
// X-Approval-Token: an Ed25519 JWT the panel signs after a human approved that
// exact call. This file verifies it against the panel key, binds it to this
// node, this client, the routed tool and the raw bytes, then consumes its jti
// once. Nothing here decides policy: a token signed by somebody else, for
// another call or client, or already spent is refused.
const (
	// apiApprovalHeader is the only place an approval token may travel (§4.4).
	apiApprovalHeader = "X-Approval-Token"
	// apiApprovalJTIHeader is agent-internal: consume writes the spent token's
	// jti on the request's own header so the request-level audit row, which is
	// emitted after the handler returns, can fill the approval_jti column. It is
	// never set on a response and the agent never forwards it; routeAudited
	// deletes any client-supplied copy before the route runs, so a caller cannot
	// write its own link into the chain.
	apiApprovalJTIHeader = "X-Agent-Approval-Jti"
	// apiApprovalBodyLimit is the default largest body the hash may cover; the
	// upload route raises it through requestBodyLimit because approval binds
	// the bytes the handler acts on.
	apiApprovalBodyLimit = maxFileWriteBytes
	// apiApprovalRiskWrite and apiApprovalRiskDestructive are the §4.2 risk classes.
	apiApprovalRiskWrite       = "write"
	apiApprovalRiskDestructive = "destructive"
)

// Stable rejection codes (§4.6, §5.4); codeArgsInvalid is shared with preconditions.
const (
	codeArgsInvalid            = "args_invalid"
	codeApprovalRequired       = "approval_required"
	codeApprovalInvalid        = "approval_invalid"
	codeApprovalNodeMismatch   = "approval_node_mismatch"
	codeApprovalClientMismatch = "approval_client_mismatch"
	codeApprovalToolMismatch   = "approval_tool_mismatch"
	codeApprovalRiskMismatch   = "approval_risk_mismatch"
	codeApprovalArgsMismatch   = "approval_args_mismatch"
	codeApprovalExpired        = "approval_expired"
	codeApprovalReplayed       = "approval_replayed"
	codeApprovalUnavailable    = "approval_unavailable"
)

// requireApprovalConfirm is the §4.7 confirm fallback Docker's destructive
// dispatch calls for tools whose rule lives in requireRouteConfirm. P9-2 removed
// the Redis key delete that used to be special-cased here, so this is now a
// plain alias; it stays because api_docker.go's table names it.
func requireApprovalConfirm(w http.ResponseWriter, r *http.Request, tool string,
	body []byte, rid string) bool {
	return requireRouteConfirm(w, r, tool, body, rid)
}

// toolRiskTable names every destructive tool; every other write keeps risk=write.
var toolRiskTable = map[string]string{
	apiToolSitesDelete:           apiApprovalRiskDestructive,
	apiToolSitesBackupRestore:    apiApprovalRiskDestructive,
	apiToolSystemProcessKill:     apiApprovalRiskDestructive, // killing a process is destructive
	apiToolDockerContainer:       apiApprovalRiskWrite,
	apiToolDockerContainerRemove: apiApprovalRiskDestructive, // removing a container is destructive
	apiToolDockerImagePull:       apiApprovalRiskWrite,       // pulling an image changes local state, not the host
	apiToolDockerImageUpload:     apiApprovalRiskWrite,       // staging an archive in the agent inbox
	apiToolDockerImageRemove:     apiApprovalRiskDestructive, // removing an image is destructive
	apiToolDockerImagePrune:      apiApprovalRiskDestructive, // pruning dangling images is destructive
	apiToolDockerCompose:         apiApprovalRiskWrite,       // writing a compose file and starting it
	apiToolDockerComposeDown:     apiApprovalRiskDestructive, // down removes the project's containers
	apiToolDockerComposeRemove:   apiApprovalRiskDestructive, // removing the project and its file is destructive
	apiToolSecurityFirewallApply: apiApprovalRiskWrite,       // scheduling a managed ufw change
	apiToolFirewallRuleAdd:       apiApprovalRiskWrite,       // adding one marked rule group
	apiToolFirewallRuleDelete:    apiApprovalRiskDestructive, // removing a marked rule group
	apiToolFirewallForwardAdd:    apiApprovalRiskWrite,       // adding a marked DNAT
	apiToolFirewallForwardDelete: apiApprovalRiskDestructive, // removing a marked DNAT
	apiToolFirewallPersist:       apiApprovalRiskWrite,       // saving the live ruleset
	apiToolSecuritySSHHarden:     apiApprovalRiskWrite,       // writing the managed sshd include and reloading
	apiToolCronWrite:             apiApprovalRiskWrite,
	apiToolCronRun:               apiApprovalRiskWrite,
	apiToolDatabaseWrite:         apiApprovalRiskWrite,       // registering, adopting or renaming a server; creating a schema
	apiToolDatabaseDelete:        apiApprovalRiskDestructive, // removing a server or a schema row
	apiToolDatabaseBackup:        apiApprovalRiskWrite,       // queueing one dump of a schema
	apiToolDatabaseBackupDelete:  apiApprovalRiskDestructive, // retiring one dump catalogue row
	apiToolDatabaseRestore:       apiApprovalRiskDestructive, // a restore replaces the live schema
}

// toolRisk is the risk class a route declares, derived from the tool not the token.
func toolRisk(tool string) string {
	if risk, ok := toolRiskTable[tool]; ok {
		return risk
	}
	return apiApprovalRiskWrite
}

// approvalVerifier is the whole gate: one panel key, one node id, one clock and
// the replay store. It is nil only when the server has no agent database, which
// turns every write into 503 approval_unavailable; the key loads lazily.
type approvalVerifier struct {
	db   *store.DB
	node string
	now  func() time.Time
	log  *slog.Logger
	// disabled is the test-only DisableApproval switch. It is a flag rather
	// than a nil verifier because nil already means "cannot verify, answer
	// 503": a server must not confuse "gate removed" with "gate broken".
	disabled bool

	// keyPath is the agent's trust anchor (paths.AgentPanelPubKey by default).
	// It is read on first use and the result is kept for the process lifetime:
	// a rotation needs a restart, and re-reading on every request would let a
	// writable file decide who can sign.
	keyPath string

	mu      sync.Mutex
	pub     ed25519.PublicKey
	lastErr string // last key-load failure, so a retry does not spam the log
}

// newApprovalVerifier builds the gate. Only a missing agent DB makes it nil:
// without approval_consumed no token can be spent, so writes must answer 503
// forever. A missing panel key is different — the panel may not exist yet — so
// the verifier is built anyway and reads the key on demand. DisableApproval
// (tests only) returns a gate that accepts everything; production never sets it.
func newApprovalVerifier(a *Agent, o APIOptions, now func() time.Time, log *slog.Logger) *approvalVerifier {
	if o.DisableApproval {
		log.Warn("agent api: approval gate disabled; file writes run unapproved")
		return &approvalVerifier{disabled: true, log: log}
	}
	if o.DB == nil {
		log.Warn("agent api: no agent database; file writes answer approval_unavailable")
		return nil
	}
	path := strings.TrimSpace(o.PanelPubKeyFile)
	if path == "" {
		path = paths.AgentPanelPubKey()
	}
	v := &approvalVerifier{db: o.DB, node: a.NodeID(), now: now, log: log, keyPath: path}
	// Best effort at startup: cache the key when the panel already published
	// it. A miss is expected on a fresh node and is retried by Require.
	_, _ = v.loadKey()
	return v
}

// publicKey returns the panel key, reading the file once it appears. A missing
// or malformed file answers 503 approval_unavailable and is retried on the next
// request: the panel may publish the key after the agent started.
func (v *approvalVerifier) publicKey(w http.ResponseWriter, rid string) (ed25519.PublicKey, bool) {
	if pub := v.cachedKey(); pub != nil {
		return pub, true
	}
	pub, err := v.loadKey()
	if err != nil {
		writeAPIError(w, http.StatusServiceUnavailable, codeApprovalUnavailable,
			"the panel approval key is not available on this node yet", rid)
		return nil, false
	}
	return pub, true
}

func (v *approvalVerifier) cachedKey() ed25519.PublicKey {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.pub
}

// loadKey reads and decodes the key under the lock: two concurrent first
// writes must produce one read and one cache fill. A failure is logged once per
// distinct message — a node waiting for its panel must not write a warning per
// request — and is never cached, so publishing the file fixes the gate without
// a restart.
func (v *approvalVerifier) loadKey() (ed25519.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.pub != nil {
		return v.pub, nil
	}
	pub, err := loadPanelPubKey(v.keyPath)
	if err != nil {
		if msg := err.Error(); msg != v.lastErr {
			v.lastErr = msg
			v.log.Warn("agent api: panel approval key is not readable yet; will retry on the next write",
				"path", v.keyPath, "err", err)
		}
		return nil, err
	}
	v.pub = pub
	v.lastErr = ""
	v.log.Info("agent api: panel approval key loaded", "path", v.keyPath)
	return pub, nil
}

// loadPanelPubKey reads the base64 Ed25519 public key the panel publishes. An
// empty path means the layout default. Any failure is returned, never ignored:
// the caller answers 503 instead of accepting unverified tokens.
func loadPanelPubKey(path string) (ed25519.PublicKey, error) {
	if strings.TrimSpace(path) == "" {
		path = paths.AgentPanelPubKey()
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return nil, fmt.Errorf("panel pubkey %s is not base64: %w", path, err)
	}
	if len(key) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("panel pubkey %s is %d bytes, want %d", path, len(key), ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(key), nil
}

// Require is the routing-level gate for one write. It answers the response
// itself and reports false on every failure, so a route reads as
// "if !s.requireApproval(...) { return }" before the handler runs.
//
// Checks run in the §4.6 order: signature, claims, then the one-time insert.
// ParseVerify enforces exp too, so an expired token is spent material either way.
func (v *approvalVerifier) Require(w http.ResponseWriter, r *http.Request, tool string) bool {
	if v.disabled {
		return true
	}
	rid := w.Header().Get("X-Request-Id")
	// The key first: a node that cannot verify anything answers 503 no matter
	// what the request carries, and the answer does not depend on the token.
	pub, ok := v.publicKey(w, rid)
	if !ok {
		return false
	}
	raw := strings.TrimSpace(r.Header.Get(apiApprovalHeader))
	if raw == "" {
		writeAPIError(w, http.StatusForbidden, codeApprovalRequired,
			"this endpoint needs an X-Approval-Token header", rid)
		return false
	}
	// The signature is checked before the body is buffered: a token nobody
	// signed must not make the agent allocate 4 MiB.
	claims, err := approvaltoken.ParseVerify(pub, raw, v.now())
	if err != nil {
		writeApprovalTokenError(w, err, rid)
		return false
	}
	body, ok := readApprovalBody(w, r, rid)
	if !ok {
		return false
	}
	if !v.bind(w, r, claims, tool, body, rid) {
		return false
	}
	// §4.7: a destructive route also needs its target repeated in the body or
	// query. The check runs before consume, so a mistyped confirm keeps the token.
	if toolRisk(tool) == apiApprovalRiskDestructive && !requireToolConfirm(w, r, tool, body, rid) {
		return false
	}
	return v.consume(w, r, claims, rid)
}

// writeApprovalTokenError maps the token package's failures onto the two public
// codes: expired is its own, malformed or badly signed is approval_invalid.
func writeApprovalTokenError(w http.ResponseWriter, err error, rid string) {
	if errors.Is(err, approvaltoken.ErrExpired) {
		writeAPIError(w, http.StatusForbidden, codeApprovalExpired, "approval token has expired", rid)
		return
	}
	writeAPIError(w, http.StatusForbidden, codeApprovalInvalid,
		"approval token is not a valid unexpired panel token", rid)
}

// bind applies §4.6 steps 4-8: the token must name this node, this client, this
// tool, the route's risk class and these exact bytes.
func (v *approvalVerifier) bind(w http.ResponseWriter, r *http.Request, c approvaltoken.Claims,
	tool string, body []byte, rid string) bool {
	switch {
	case c.Audience != approvalAudience(v.node) || c.NodeID != v.node:
		writeAPIError(w, http.StatusForbidden, codeApprovalNodeMismatch,
			"approval token was issued for another node", rid)
	case c.ClientID != apiClientIDLocal:
		writeAPIError(w, http.StatusForbidden, codeApprovalClientMismatch,
			"approval token was issued for another client", rid)
	case c.Tool != tool:
		writeAPIError(w, http.StatusForbidden, codeApprovalToolMismatch,
			"approval token is for another tool", rid)
	case c.Risk != toolRisk(tool):
		writeAPIError(w, http.StatusForbidden, codeApprovalRiskMismatch,
			"approval token was issued for a different risk class", rid)
	case c.ArgsHash != approvaltoken.ArgsHash(r.Method, r.URL.RequestURI(), body):
		writeAPIError(w, http.StatusForbidden, codeApprovalArgsMismatch,
			"approval token is bound to a different request", rid)
	default:
		return true
	}
	return false
}

// consume is §4.6 step 10. The (client_id, jti) primary key makes the insert
// itself the replay check: ON CONFLICT DO NOTHING turns a repeat into zero rows
// instead of a driver-specific constraint error, and the row lands before the
// handler runs. exp is stored (plus the clock skew) so a sweeper can drop spent
// rows and every claim is kept for reconciliation with the panel's approvals.
func (v *approvalVerifier) consume(w http.ResponseWriter, r *http.Request,
	c approvaltoken.Claims, rid string) bool {
	res, err := v.db.SQL().ExecContext(r.Context(), `INSERT INTO approval_consumed
		(jti, approval_id, client_id, node_id, tool, args_hash, consumed_at, exp)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT DO NOTHING`,
		c.JTI, c.ApprovalID, c.ClientID, c.NodeID, c.Tool, c.ArgsHash,
		v.now().UnixMilli(), approvalExpiryMillis(c.ExpiresAt))
	if err != nil {
		v.log.Error("agent api: consume approval token", "err", err, "request_id", rid)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot record the approval token", rid)
		return false
	}
	n, err := res.RowsAffected()
	if err != nil {
		v.log.Error("agent api: approval rows affected", "err", err, "request_id", rid)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot record the approval token", rid)
		return false
	}
	if n == 0 {
		writeAPIError(w, http.StatusConflict, codeApprovalReplayed,
			"approval token has already been used", rid)
		return false
	}
	// The row is committed, so this token is spent and nothing can fail between
	// here and the handler over the approval itself. Publish the jti to the
	// request's internal header: the audit tail reads it after the handler to
	// link its row to approval_consumed. It stays on the request and never
	// reaches the response.
	r.Header.Set(apiApprovalJTIHeader, c.JTI)
	return true
}

// readApprovalBody buffers the body so the hash covers the real bytes and hands
// the handler a fresh reader. The cap follows the route (4 MiB for a small
// write, 64 MiB for an upload), so a body too large to hash is the same body
// the handler would reject; an absent body hashes as empty, which is what a
// DELETE carries.
func readApprovalBody(w http.ResponseWriter, r *http.Request, rid string) ([]byte, bool) {
	if r.Body == nil {
		return nil, true
	}
	limit := requestBodyLimit(r)
	if r.ContentLength > limit {
		writePayloadTooLarge(w, rid, "request body exceeds the endpoint limit")
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot read request body", rid)
		return nil, false
	}
	if int64(len(body)) > limit {
		writePayloadTooLarge(w, rid, "request body exceeds the endpoint limit")
		return nil, false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	return body, true
}

// requireApproval is the gate the routing helpers call. It exists so a nil
// verifier is one explicit 503 instead of a nil check at every route.
func (s *APIServer) requireApproval(w http.ResponseWriter, r *http.Request, tool, rid string) bool {
	if s.approval == nil {
		writeAPIError(w, http.StatusServiceUnavailable, codeApprovalUnavailable,
			"approval token verification is not configured on this node", rid)
		return false
	}
	return s.approval.Require(w, r, tool)
}

// approvalAudience is the aud claim of §4.2.
func approvalAudience(nodeID string) string { return "agent:" + nodeID }

// approvalExpiryMillis converts a token's exp (unix seconds) into the
// millisecond deadline the table stores, keeping the row for one skew period
// after the token itself stops verifying (§4.6.1).
func approvalExpiryMillis(exp int64) int64 {
	return (exp + int64(approvaltoken.Skew/time.Second)) * 1000
}
