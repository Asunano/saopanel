package agentcore

// P4b-3: the read side of the signed application index (agent-api §9.3).
// internal/appstore/index owns the cache, the Ed25519 verification and the
// network refresh; this route only reports the snapshot the manager last
// verified. A GET never refreshes: the panel may poll it while rendering the
// appstore page, and a poll must not become a download (or a spent signature
// check) per request.
//
// P4b-4 adds the one write of the surface: POST /v1/apps/index/refresh. It is
// the explicit click that does what the poll must not do, so it is synchronous
// (200 with the refreshed status) rather than a 202 job: the caller is a human
// waiting on a button, and the manager already serialises refreshes behind one
// lock. A slow source therefore holds the request open for up to
// appIndexRefreshTimeout; the alternative — queueing a job — would need a runner
// that also writes the index cache, which this milestone does not own.
//
// The status does not need the installed-app ledger. A node whose database is
// missing still answers with the index mode, because that is where a broken
// source is explained (appstore_index_config_invalid); answering 503 because
// the ledger is also missing would hide the reason the panel needs.

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"saopanel/internal/appstore/index"
	"saopanel/internal/core/rt"
	"saopanel/pkg/agentapi"
)

// appIndexCacheDir is the signed index cache inside the agent data root. The
// agent owns this cache the way the panel owns its own (<root>/state/appstore):
// the tree is per node, so two nodes never share a verified generation, and a
// reinstall of the panel cannot leave the agent reading another node's index.
func appIndexCacheDir(root string) string {
	return filepath.Join(filepath.Clean(root), "state", "appstore", "index")
}

// newAppIndexManager builds the server's default manager. The source is
// configuration only — the environment, never a request argument — and the
// cache lives under the agent data root.
//
// Construction performs no I/O: index.New validates the pair and returns a
// manager whose status is the initial one, so neither Load nor Refresh runs
// here. An agent that starts does not download an index, and a test server
// cannot reach the network because it was built.
//
// No data root means no cache directory. A manager without one could never
// load a generation and, with a source configured, would only report
// appstore_index_config_invalid; nil says "unconfigured" instead, and the
// status route already answers that for a nil manager. The alternative —
// falling back to the deployment root — would have the agent read a cache it
// does not own.
func newAppIndexManager(a *Agent, log *slog.Logger) *index.Manager {
	root := strings.TrimSpace(a.opts.Root)
	if root == "" {
		root = strings.TrimSpace(a.opts.DataDir)
	}
	if root == "" || !filepath.IsAbs(root) {
		return nil
	}
	return index.New(index.Config{
		URL:        os.Getenv(index.EnvURL),
		PublicKey:  os.Getenv(index.EnvPublicKey),
		CacheDir:   appIndexCacheDir(root),
		MirrorMode: a.currentMirrorMode,
	}, log)
}

// WarmAppIndex primes the signed index cache in the background when a source
// is configured. A fresh install has no cache yet; fetching once at startup
// lets the first app-store visit show the verified signed index instead of
// waiting for a manual "更新索引" click. Failures only log: local manifests and
// any previous verified generation stay active.
func (s *APIServer) WarmAppIndex(ctx context.Context) {
	if s == nil || s.appIndex == nil || !s.appIndex.Configured() {
		return
	}
	rt.Go("agent.appstore.warm", func(ctx context.Context) {
		if err := s.appIndex.Load(ctx); err != nil {
			s.log.Warn("appstore index cache load failed", "err", err)
		}
		if s.appIndex.Status().Cached {
			return
		}
		warmCtx, cancel := context.WithTimeout(ctx, appIndexRefreshTimeout)
		defer cancel()
		if _, err := s.appIndex.Refresh(warmCtx); err != nil {
			s.log.Warn("appstore index warm refresh failed", "err", err)
			return
		}
		st := s.appIndex.Status()
		s.log.Info("appstore index warmed", "source", st.Source, "apps", st.ManifestCount)
	})
}

// apiPathAppsIndex is matched before /v1/apps/{id}: "index" is a reserved
// segment and never an installed app id, even if a row with that id exists.
const apiPathAppsIndex = apiPathApps + "/index"

// apiPathAppsIndexRefresh is the index surface's only write. It is matched
// before appPathSegments too: the path is three segments, which that split
// would answer with 404, and "index" must never be read as an app id.
const apiPathAppsIndexRefresh = apiPathAppsIndex + "/refresh"

const (
	// apiCodeAppIndexUnconfigured is the manager's own stable code (index.
	// CodeUnconfigured). Reusing the constant keeps the answer to "refresh a
	// node with no source" identical to the code its status explains, so the
	// panel has one string to branch on.
	apiCodeAppIndexUnconfigured = index.CodeUnconfigured

	// appIndexRefreshTimeout bounds one synchronous refresh. The manager's HTTP
	// client allows 20s per request, but a refresh fetches the index, its
	// signature and up to MaxApps manifests, so the request as a whole needs
	// its own bound: a source that trickles must not hold this route open
	// forever. On expiry Refresh returns a coded download failure and the
	// previously verified generation stays active, exactly as on any other
	// failure path.
	appIndexRefreshTimeout = 2 * time.Minute
)

// init registers the index tool with runWrite's method table. The tool id
// lives with the approval catalogue (api_approval_tools.go); this file is the
// route that uses it, so the method is declared here beside the handler.
func init() {
	writeToolMethod[apiToolAppstoreIndex] = http.MethodPost
}

// handleAppIndexRefresh answers POST /v1/apps/index/refresh.
//
// The order is the one every app write uses: method, readiness, then runWrite
// (idempotency -> approval -> handler). The readiness gate runs before the
// approval on purpose: a node with no source cannot refresh whatever the token
// says, so spending a human decision on it would be the wrong ask. A GET is
// 405 and not a refresh: the read is the status route, and a poll must never
// become a download.
func (s *APIServer) handleAppIndexRefresh(w http.ResponseWriter, r *http.Request, rid string) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, rid, http.MethodPost)
		return
	}
	if !s.appIndexRefreshable(w, rid) {
		return
	}
	// The server's 30s WriteTimeout is shorter than one full refresh (index +
	// signature + every manifest, bounded at 2 minutes). Raise this response's
	// deadline before the synchronous handler starts.
	extendWriteDeadline(w, appIndexRefreshTimeout+writeDeadlineMargin)
	s.runWrite(w, r, apiToolAppstoreIndex, rid, s.refreshAppIndex)
}

// appIndexRefreshable is the fail-closed gate for the refresh. A nil manager
// means this server has no agent data root, so it has no cache to verify a
// generation into; a manager with an unusable source pair (no env, half a pair,
// a bad URL or key) reports Configured()==false and can only fail. Both answer
// appstore_index_unconfigured, the same code the GET status explains, so the
// panel needs no separate branch.
func (s *APIServer) appIndexRefreshable(w http.ResponseWriter, rid string) bool {
	if s.appIndex != nil && s.appIndex.Configured() {
		return true
	}
	writeAPIError(w, http.StatusServiceUnavailable, apiCodeAppIndexUnconfigured,
		"no usable signed application index source is configured on this node", rid)
	return false
}

// refreshAppIndex performs the one synchronous refresh and answers with the
// status the manager returns, never with app rows: the refresh changes the
// catalogue, not the installed ledger, and the panel reads the rows from
// GET /v1/apps.
//
// A failure is an error response that carries the manager's stable index code
// (appstore_index_download_failed and friends), mapped to HTTP status the way
// the legacy panel module mapped it. The body does not repeat the manager's
// prose — it can name the cache path — but the same reason is still in
// GET /v1/apps/index's last_error/last_error_code, so a panel that shows the
// failure can read it from the status it already polls.
func (s *APIServer) refreshAppIndex(w http.ResponseWriter, r *http.Request, rid string) {
	ctx, cancel := context.WithTimeout(r.Context(), appIndexRefreshTimeout)
	defer cancel()
	st, err := s.appIndex.Refresh(ctx)
	if err != nil {
		code := index.CodeOf(err)
		s.log.Warn("agent api: app index refresh failed", "code", code, "err", err)
		writeAPIError(w, appIndexErrorStatus(code), code,
			"cannot refresh the application index", rid)
		return
	}
	s.log.Info("agent api: app index refreshed", "apps", st.ManifestCount, "mode", st.Mode)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK:        true,
		Data:      apiAppIndexStatus(st),
		RequestID: rid,
	})
}

// appIndexErrorStatus maps the manager's index code to the HTTP status. This is
// the split the legacy panel module already answered (index_http.go), kept so a
// panel that spoke to both routes sees the same class per failure: an
// unusable source is 503, a source that served something unverifiable is 422, a
// source that could not be reached is 502, and a node that could not write its
// own cache is 500. An uncoded error falls to 502: the code would be "internal",
// but the failure still came from the refresh path.
func appIndexErrorStatus(code string) int {
	switch code {
	case index.CodeUnconfigured, index.CodeConfigInvalid:
		return http.StatusServiceUnavailable
	case index.CodeSignatureInvalid, index.CodeIndexInvalid,
		index.CodeManifestChecksum, index.CodeManifestInvalid:
		return http.StatusUnprocessableEntity
	case index.CodeCacheWriteFailed, index.CodeCacheInvalid:
		return http.StatusInternalServerError
	default:
		return http.StatusBadGateway
	}
}

// handleAppIndex answers GET /v1/apps/index with the manager's status.
func (s *APIServer) handleAppIndex(w http.ResponseWriter, r *http.Request, rid string) {
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK:        true,
		Data:      apiAppIndexStatus(s.appIndexStatus(r.Context())),
		RequestID: rid,
	})
}

// appIndexStatus is the only place the manager is read. A nil manager means the
// server has no agent data root, so it has no cache to serve a signed
// generation from, and the truthful answer is "unconfigured", not "local":
// there is no manager to confirm that the packaged manifests are what this node
// serves, and an invented local status would read as a healthy catalogue.
func (s *APIServer) appIndexStatus(ctx context.Context) index.Status {
	if s.appIndex == nil {
		return index.Status{Mode: "unconfigured"}
	}
	// TryLoad reads current.json once and never waits behind a refresh, so an
	// agent that just restarted serves its cached generation without a
	// download, while a request during a refresh still answers immediately.
	s.appIndex.TryLoad(ctx)
	return s.appIndex.Status()
}

// apiAppIndexStatus maps the index package's status to the wire DTO. The
// mapping is explicit rather than a type alias: pkg/agentapi is the contract
// and must not depend on an internal package, and a field added to the manager
// has to be a deliberate wire change.
func apiAppIndexStatus(st index.Status) agentapi.AppIndexStatus {
	return agentapi.AppIndexStatus{
		Configured:    st.Configured,
		Mode:          st.Mode,
		Source:        st.Source,
		GeneratedAt:   st.GeneratedAt,
		LastRefreshAt: st.LastRefreshAt,
		LastError:     st.LastError,
		LastErrorCode: st.LastErrorCode,
		ManifestCount: st.ManifestCount,
		Cached:        st.Cached,
	}
}
