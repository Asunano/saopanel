package agentcore

// P5b: the agent's trust list for panel-issued, read-only client JWTs
// (docs/design/agent-api.md §3.1-3.3). The static local-admin token stays the
// primary break-glass credential; this file adds the optional second anchor.
//
// client_keys.json is a panel-owned trust copy, one array of registered public
// keys. A missing file, an empty array or a malformed one only disables JWTs:
// the static token must keep working, so nothing here fails server startup.

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"saopanel/internal/paths"
	"saopanel/pkg/clientjwt"
)

const (
	// clientKeysFilename is the trust copy's name inside etc/agent. The panel
	// writes it 0600 root:root; the agent only reads it.
	clientKeysFilename = "client_keys.json"
	// clientJWTRole is audit-only, like every role claim: the agent authorises
	// through scopes and never through this string (§3.2).
	clientJWTRole = "reader"
	// clientJWTRequiredScope is the only coarse capability P5b grants a JWT
	// client: reads and nothing else (§3.3).
	clientJWTRequiredScope = "*:read"
)

// clientKeyRecord is one entry of client_keys.json. Empty node_ids means every
// node, matching panel_client_keys; enabled must be explicit because a missing
// field must not silently trust a key.
type clientKeyRecord struct {
	KID       string   `json:"kid"`
	ClientID  string   `json:"client_id"`
	PublicKey string   `json:"public_key"`
	Scopes    []string `json:"scopes"`
	NodeIDs   []string `json:"node_ids"`
	Enabled   bool     `json:"enabled"`
}

// trustedClient is one record after validation: the decoded key and the
// policy that record carries.
type trustedClient struct {
	kid       string
	clientID  string
	publicKey ed25519.PublicKey
	scopes    []string
	nodeIDs   []string
	enabled   bool
}

// clientTrust is the loaded trust list. It is safe for concurrent reads: the
// map is built once in newClientTrust and never mutated afterwards.
type clientTrust struct {
	path string
	now  func() time.Time
	log  *slog.Logger

	mu      sync.RWMutex
	keys    map[string]trustedClient
	modTime time.Time
	size    int64
}

// newClientTrust loads the trust list. An empty path means the layout default
// (etc/agent/client_keys.json), resolved now so --root is honoured. The result
// is never nil: no trusted key is a valid state, not an error.
func newClientTrust(path string, now func() time.Time, log *slog.Logger) *clientTrust {
	path = strings.TrimSpace(path)
	if path == "" {
		path = filepath.Join(paths.AgentDir(), clientKeysFilename)
	}
	if now == nil {
		now = time.Now
	}
	if log == nil {
		log = slog.Default()
	}
	keys, modTime, size := loadClientTrustSnapshot(path, log)
	return &clientTrust{path: path, now: now, log: log, keys: keys, modTime: modTime, size: size}
}

// loadClientTrustSnapshot reads the file and returns the stat identity used to
// notice a rotation without re-parsing on every request.
func loadClientTrustSnapshot(path string, log *slog.Logger) (map[string]trustedClient, time.Time, int64) {
	info, err := os.Stat(path)
	if err != nil {
		return loadClientTrust(path, log), time.Time{}, 0
	}
	return loadClientTrust(path, log), info.ModTime(), info.Size()
}

// refresh re-reads the trust file when its stat identity changed. The panel
// owns the file; a rotation must not require an agent restart.
func (t *clientTrust) refresh() {
	if t == nil || t.path == "" {
		return
	}
	info, err := os.Stat(t.path)
	if err != nil {
		t.mu.Lock()
		t.keys, t.modTime, t.size = nil, time.Time{}, 0
		t.mu.Unlock()
		return
	}
	t.mu.RLock()
	same := info.ModTime().Equal(t.modTime) && info.Size() == t.size
	t.mu.RUnlock()
	if same {
		return
	}
	keys, modTime, size := loadClientTrustSnapshot(t.path, t.log)
	t.mu.Lock()
	t.keys, t.modTime, t.size = keys, modTime, size
	t.mu.Unlock()
}

// loadClientTrust reads and validates the whole file. Any malformed entry
// disables the entire list rather than trusting a half-understood file: the
// static token is still available as the break-glass path.
func loadClientTrust(path string, log *slog.Logger) map[string]trustedClient {
	raw, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Warn("agent api: client_keys.json is not readable; JWT clients are disabled",
				"path", path, "err", err)
		}
		return nil
	}
	var records []clientKeyRecord
	if err := json.Unmarshal(raw, &records); err != nil {
		log.Warn("agent api: client_keys.json is malformed; JWT clients are disabled",
			"path", path, "err", err)
		return nil
	}
	if len(records) == 0 {
		return nil
	}
	keys := make(map[string]trustedClient, len(records))
	for _, record := range records {
		key, err := trustedFromRecord(record)
		if err != nil {
			log.Warn("agent api: client_keys.json has an invalid entry; JWT clients are disabled",
				"path", path, "kid", record.KID, "err", err)
			return nil
		}
		if _, exists := keys[key.kid]; exists {
			log.Warn("agent api: client_keys.json repeats a kid; JWT clients are disabled",
				"path", path, "kid", key.kid)
			return nil
		}
		keys[key.kid] = key
	}
	return keys
}

// trustedFromRecord validates the fields the trust check depends on. The
// public key is raw Ed25519 bytes in unpadded base64url (§3.1).
func trustedFromRecord(record clientKeyRecord) (trustedClient, error) {
	kid := strings.TrimSpace(record.KID)
	if kid == "" {
		return trustedClient{}, errors.New("kid is empty")
	}
	clientID := strings.TrimSpace(record.ClientID)
	if clientID == "" {
		return trustedClient{}, errors.New("client_id is empty")
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(record.PublicKey))
	if err != nil {
		return trustedClient{}, fmt.Errorf("public_key is not base64url: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return trustedClient{}, fmt.Errorf("public_key is %d bytes, want %d", len(raw), ed25519.PublicKeySize)
	}
	return trustedClient{
		kid: kid, clientID: clientID, publicKey: ed25519.PublicKey(raw),
		scopes: append([]string(nil), record.Scopes...), nodeIDs: append([]string(nil), record.NodeIDs...),
		enabled: record.Enabled,
	}, nil
}

// Verify authenticates one compact token for nodeID. Every failure is the same
// 401 token_invalid at the HTTP edge: the response must not tell a caller
// whether the kid, node or signature was the problem.
func (t *clientTrust) Verify(token, nodeID string) (APIIdentity, error) {
	if t == nil {
		return APIIdentity{}, errors.New("no client keys are trusted")
	}
	t.refresh()
	kid, err := clientjwt.KeyID(token)
	if err != nil {
		return APIIdentity{}, fmt.Errorf("client jwt header: %w", err)
	}
	t.mu.RLock()
	key, ok := t.keys[kid]
	hasKeys := len(t.keys) > 0
	t.mu.RUnlock()
	if !hasKeys {
		return APIIdentity{}, errors.New("no client keys are trusted")
	}
	if !ok {
		return APIIdentity{}, errors.New("client jwt kid is not trusted")
	}
	if !key.enabled {
		return APIIdentity{}, errors.New("client jwt kid is disabled")
	}
	if !key.allowsNode(nodeID) {
		return APIIdentity{}, errors.New("client jwt kid is not trusted for this node")
	}
	claims, err := clientjwt.Verify(key.publicKey, token, clientjwt.VerifyOptions{
		Now: t.now(), Audience: "agent:" + nodeID, NodeID: nodeID,
		RequiredScope: clientJWTRequiredScope,
	})
	if err != nil {
		return APIIdentity{}, err
	}
	if claims.ClientID != key.clientID {
		return APIIdentity{}, errors.New("client jwt client_id does not match its trusted kid")
	}
	scopes := clientjwt.IntersectScopes(claims.Scopes, key.scopes)
	if len(scopes) == 0 {
		return APIIdentity{}, errors.New("client jwt grants no read scope this key allows")
	}
	return APIIdentity{
		ClientID: claims.ClientID,
		Sub:      claims.Subject,
		Role:     clientJWTRole,
		Scopes:   scopes,
		Auth:     "jwt",
	}, nil
}

// allowsNode applies the per-key node scope; an empty list means every node.
func (k trustedClient) allowsNode(nodeID string) bool {
	if len(k.nodeIDs) == 0 {
		return true
	}
	for _, id := range k.nodeIDs {
		if strings.TrimSpace(id) == nodeID {
			return true
		}
	}
	return false
}

// Records returns the current trust copy. It is the shape a panel can deploy;
// public keys only, never a private key.
func (t *clientTrust) Records() []clientKeyRecord {
	if t == nil {
		return nil
	}
	t.refresh()
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]clientKeyRecord, 0, len(t.keys))
	for _, k := range t.keys {
		out = append(out, clientKeyRecord{
			KID: k.kid, ClientID: k.clientID,
			PublicKey: base64.RawURLEncoding.EncodeToString(k.publicKey),
			Scopes:    append([]string(nil), k.scopes...), NodeIDs: append([]string(nil), k.nodeIDs...),
			Enabled: k.enabled,
		})
	}
	return out
}

// Replace validates and atomically replaces the whole trust copy, then makes
// it effective without a restart. A malformed entry rejects the whole write:
// a half-trusted file is worse than the previous one.
func (t *clientTrust) Replace(records []clientKeyRecord) error {
	keys := make(map[string]trustedClient, len(records))
	for _, record := range records {
		key, err := trustedFromRecord(record)
		if err != nil {
			return err
		}
		if _, exists := keys[key.kid]; exists {
			return fmt.Errorf("kid %q is repeated", key.kid)
		}
		keys[key.kid] = key
	}
	raw, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(t.path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".client_keys-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, t.path); err != nil {
		return err
	}
	t.mu.Lock()
	t.keys = keys
	t.modTime = time.Time{}
	t.size = 0
	t.mu.Unlock()
	t.refresh()
	return nil
}
