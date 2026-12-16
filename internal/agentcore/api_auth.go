package agentcore

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"saopanel/internal/paths"
)

// The P1 credential is the per-node static local-admin token (§3.4): a 32-byte
// random value in a 0640 root:saopanel file, compared in constant time and
// accepted on loopback only (the listener binds nothing else). It maps to
// exactly one principal. Panel-issued JWTs, scopes beyond local-admin and
// approval tokens arrive with the write endpoints in P2+.
const (
	apiClientIDLocal = "local"
	apiScopeLocal    = "local-admin"
	// apiTokenBytes is the minimum §3.4 size: 32 random bytes, hex encoded.
	apiTokenBytes = 32

	// The credential's file permissions (path-model §4). The panel authenticates
	// every node call with this token, so it must be able to read it: 0640 lets
	// the saopanel group read and nobody else, and keeps the file unwritable to
	// the panel. The directory is 1770 for the same reason — the panel creates
	// panel_ed25519.pub next to the token — while agent.yaml and the node
	// credential in it stay 0600 root:root.
	//
	// The sticky bit is not decoration: 0770 would let the panel (a group member
	// with write on the directory) rename or unlink agent.yaml and token even
	// though it can neither read nor write them, and replacing the node's config
	// or credential is enough to take the node over. With 1770 only the file's
	// owner (root) or the directory's owner (root) may delete or rename an
	// entry, so the panel can still create its own public key and nothing else.
	//
	// os.Chmod takes Go's FileMode, whose sticky bit is os.ModeSticky and not
	// the 0o1000 of the textual mode: 0o1770 alone is masked down to 0770 by
	// FileMode.Perm(), so the bit has to be OR-ed in (verified by stat).
	apiTokenMode    = 0o640
	apiTokenDirMode = 0o1770 | os.ModeSticky
	// apiAuthStatic is the local administrator credential class: the only
	// identity the full-root file manager is granted to (M-1).
	apiAuthStatic = "static"

	// apiTokenGroup is the account the panel runs as; install.sh (or the image)
	// creates it.
	apiTokenGroup = "saopanel"
)

// APIIdentity is what a successful bearer check proves. P1 always reports the
// same principal; the fields exist so audit rows and scope checks do not have to
// change shape when more credential types land.
type APIIdentity struct {
	ClientID string
	Sub      string
	Role     string
	Scopes   []string
	Auth     string // "static" — the only value P1 can produce
}

// localAdminIdentity is the documented mapping (§3.4). Scopes is a fresh slice
// per call so a caller cannot append to another request's identity.
func localAdminIdentity() APIIdentity {
	return APIIdentity{
		ClientID: apiClientIDLocal,
		Sub:      "static",
		Role:     "admin",
		Scopes:   []string{apiScopeLocal},
		Auth:     apiAuthStatic,
	}
}

type apiIdentityKey struct{}

func withAPIIdentity(ctx context.Context, id APIIdentity) context.Context {
	return context.WithValue(ctx, apiIdentityKey{}, id)
}

// APIIdentityFromContext returns the principal a request was authenticated as.
// ok is false only for a request that never passed the bearer check.
func APIIdentityFromContext(ctx context.Context) (APIIdentity, bool) {
	id, ok := ctx.Value(apiIdentityKey{}).(APIIdentity)
	return id, ok
}

// apiAuth holds the token for the life of the process. It is never logged,
// echoed in a response or placed in a URL: it is root-equivalent material.
// trust is the optional client-key list; nil (or empty) keeps JWTs closed and
// leaves the static token as the only credential.
type apiAuth struct {
	token  []byte
	nodeID string
	trust  *clientTrust
}

// newAPIAuth loads the token file, creating it on first use. An empty path
// means the layout default (etc/agent/api.token), resolved at call time so a
// non-default root is honoured.
func newAPIAuth(path string, log *slog.Logger) (*apiAuth, error) {
	if strings.TrimSpace(path) == "" {
		path = paths.AgentAPIToken()
	}
	token, created, err := loadAPIToken(path)
	if err != nil {
		return nil, err
	}
	if created && log != nil {
		log.Info("agent API token created", "path", path, "mode", "0640")
	}
	return &apiAuth{token: token}, nil
}

// newAPIServerAuth loads the bearer token and the optional client-key trust
// list. Extracted from NewAPIServer so the constructor stays inside the
// architecture function budget.
func newAPIServerAuth(a *Agent, o APIOptions, log *slog.Logger, now func() time.Time) (*apiAuth, error) {
	auth, err := newAPIAuth(strings.TrimSpace(o.TokenFile), log)
	if err != nil {
		return nil, err
	}
	auth.nodeID = a.NodeID()
	auth.trust = newClientTrust(strings.TrimSpace(o.ClientKeysFile), now, log)
	return auth, nil
}

// authenticate returns the identity on success, or the §3.5 code and a message
// that is safe to return (it never contains the presented value).
func (a *apiAuth) authenticate(r *http.Request) (APIIdentity, string, string) {
	raw := strings.TrimSpace(r.Header.Get("Authorization"))
	if raw == "" {
		return APIIdentity{}, "unauthenticated", "Authorization: Bearer <local-admin token> is required"
	}
	scheme, tok, ok := strings.Cut(raw, " ")
	if !ok || !strings.EqualFold(scheme, "bearer") {
		return APIIdentity{}, "unauthenticated", "Authorization header must be a Bearer token"
	}
	tok = strings.TrimSpace(tok)
	if subtle.ConstantTimeCompare([]byte(tok), a.token) == 1 {
		return localAdminIdentity(), "", ""
	}
	// The static token is checked first and wins; a compact JWT is a fallback
	// only when the presented value has the three segments it needs.
	if a.trust != nil && strings.Count(tok, ".") == 2 {
		ident, err := a.trust.Verify(tok, a.nodeID)
		if err == nil {
			return ident, "", ""
		}
	}
	return APIIdentity{}, "token_invalid", "bearer token is neither this node's local-admin token nor a trusted client JWT"
}

// loadAPIToken reads the token file, creating it when it does not exist yet.
// Everything else fails closed: a missing token on a writable tree is created,
// but a mode wider than 0640, an unreadable file or an empty one stops the agent
// instead of starting an API nobody can authenticate to.
//
// The mode is also repaired on load: installs that predate the panel/agent split
// (path-model §4) left the token 0600 root:root, which the panel cannot read, so
// every node call answered 503. A 0600 file is chmod'ed to 0640 and, when the
// saopanel group exists, chowned root:saopanel.
func loadAPIToken(path string) ([]byte, bool, error) {
	if strings.TrimSpace(path) == "" {
		return nil, false, errors.New("agent API token: file path is empty")
	}
	fi, err := os.Stat(path)
	switch {
	case err == nil:
		if !fi.Mode().IsRegular() {
			return nil, false, fmt.Errorf("agent API token %s is not a regular file", path)
		}
		if perm := fi.Mode().Perm(); perm != 0o600 && perm != apiTokenMode {
			return nil, false, fmt.Errorf("agent API token %s is mode %04o, want 0600 or 0640 (group saopanel read-only)", path, perm)
		}
		if err := secureAPIToken(path); err != nil {
			return nil, false, err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, false, fmt.Errorf("read agent API token %s: %w", path, err)
		}
		tok := strings.TrimSpace(string(raw))
		if tok == "" {
			return nil, false, fmt.Errorf("agent API token %s is empty", path)
		}
		return []byte(tok), false, nil
	case errors.Is(err, fs.ErrNotExist):
		tok, err := writeAPIToken(path)
		return tok, err == nil, err
	default:
		return nil, false, fmt.Errorf("stat agent API token %s: %w", path, err)
	}
}

// writeAPIToken creates the directory, writes 32 random bytes as hex and then
// applies secureAPIToken. WriteFile's mode is filtered by umask and ignored for
// an existing file, so the chmod in secureAPIToken is the promise, not the
// decoration; the file is 0600 for the moment between write and chmod.
func writeAPIToken(path string) ([]byte, error) {
	var b [apiTokenBytes]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, fmt.Errorf("generate agent API token: %w", err)
	}
	tok := []byte(hex.EncodeToString(b[:]))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create agent API token dir: %w", err)
	}
	if err := os.WriteFile(path, append(tok, '\n'), 0o600); err != nil {
		return nil, fmt.Errorf("write agent API token %s: %w", path, err)
	}
	if err := secureAPIToken(path); err != nil {
		return nil, err
	}
	return tok, nil
}

// secureAPIToken applies the documented ownership to one token file and, for the
// layout's own etc/agent, to its directory.
func secureAPIToken(path string) error {
	if err := os.Chmod(path, apiTokenMode); err != nil {
		return fmt.Errorf("chmod agent API token %s: %w", path, err)
	}
	chownAgentGroup(path)
	return openAPITokenDir(path)
}

// openAPITokenDir widens the directory that holds the layout's token to
// 1770 root:saopanel: the panel enters it to read api.token (0640) and creates
// panel_ed25519.pub in it, while agent.yaml and the node credential stay
// 0600 root:root. Without it the panel's approval key cannot be written and
// every write endpoint answers 503 (found in the P4 Docker smoke). The sticky
// bit keeps that grant to "enter, read, create": a group member may not rename
// or unlink the root-owned files already there.
//
// Only this layout's etc/agent is touched. A token file at a path the operator
// configured keeps the mode and owner of the directory it was put in: the agent
// does not own that directory.
func openAPITokenDir(path string) error {
	if !isLayoutAPIToken(path) {
		return nil
	}
	dir := filepath.Dir(path)
	if _, err := os.Stat(dir); err != nil {
		// The write path just created it; a missing directory here means the file
		// itself vanished, which the caller reports. Nothing to widen.
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("stat agent API token dir %s: %w", dir, err)
	}
	if err := os.Chmod(dir, apiTokenDirMode); err != nil {
		return fmt.Errorf("chmod agent API token dir %s: %w", dir, err)
	}
	chownAgentGroup(dir)
	return nil
}

// isLayoutAPIToken reports whether path is this process's etc/agent/api.token.
// The layout is resolved per call, so --root and SAOPANEL_ROOT are honoured.
func isLayoutAPIToken(path string) bool {
	return filepath.Clean(path) == filepath.Clean(paths.AgentAPIToken())
}

// chownAgentGroup hands path to root:saopanel when that group exists. Both
// shortfalls are deliberately not errors: the group is absent on a checkout, a
// node installed before any panel, or a unit test, and changing ownership needs
// root. The mode is what decides who may read, so the credential is still
// correct there — only the panel's own read needs the group.
func chownAgentGroup(path string) {
	gid, ok := agentGroupGID()
	if !ok {
		return
	}
	_ = os.Chown(path, 0, gid)
}

// agentGroupGID resolves the panel's group. ok is false when the machine has no
// such group, which is the normal state outside a panel install.
func agentGroupGID() (int, bool) {
	g, err := user.LookupGroup(apiTokenGroup)
	if err != nil {
		return 0, false
	}
	gid, err := strconv.Atoi(g.Gid)
	if err != nil {
		return 0, false
	}
	return gid, true
}
