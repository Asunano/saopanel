package agentcore

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"saopanel/internal/appstore/index"
	"saopanel/internal/core/appstorerepo"
	"saopanel/internal/core/cronrepo"
	"saopanel/internal/core/databaserepo"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/rt"
	"saopanel/internal/core/safety/pipeline"
	"saopanel/internal/core/store"
	"saopanel/internal/core/tlsreload"
	"saopanel/internal/core/trash"
	"saopanel/internal/loglife"
	"saopanel/internal/selfbackup"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

// The HTTP surface (§2.5, §9.16): every /v1 request needs the bearer token.
const (
	apiPathHealth       = "/v1/health"
	apiPathCapabilities = "/v1/capabilities"
	apiPathInventory    = "/v1/inventory"

	// apiListenDefault keeps a directly constructed server usable.
	apiListenDefault = "127.0.0.1:7443"

	// §2.6: 1 MiB JSON request, 4 MiB JSON response; both are published in
	// capabilities and enforced here.
	maxRequestBytes      = 1 << 20
	maxJSONResponseBytes = 4 << 20

	// apiReadHeaderTimeout bounds a slow header; requests follow §2.6's 30s.
	apiReadHeaderTimeout = 5 * time.Second
	apiRequestTimeout    = 30 * time.Second
	apiIdleTimeout       = 60 * time.Second
	apiMaxHeaderBytes    = 64 << 10
)

// APIOptions configures the loopback listener; zero keeps 127.0.0.1:7443.
type APIOptions struct {
	Listen    string
	TokenFile string
	Logger    *slog.Logger
	// Now is the clock used by health/capabilities and for startedAt. Tests
	// pin it; production leaves it nil.
	Now func() time.Time
	// DB is the agent database (state/node.db): the approval_consumed table and
	// the installed-app ledger. Without it those endpoints answer 503.
	DB *store.DB
	// PanelPubKeyFile is the panel approval key (default paths.AgentPanelPubKey()).
	PanelPubKeyFile string
	// ClientKeysFile is the optional client-token trust list. Empty means
	// paths.AgentDir()/client_keys.json; a missing or malformed file disables
	// JWTs but not the static token.
	ClientKeysFile string
	// LogLifecycle is the agent-owned panel/site log rotation manager. Nil
	// answers 503 lifecycle_unavailable.
	LogLifecycle *loglife.Manager
	// PanelBackups is the agent-owned panel DB/auth-key backup service.
	PanelBackups *selfbackup.Service
	// DisableApproval skips the approval gate. Tests only: a production
	// write without a panel decision is exactly what P2b exists to prevent.
	DisableApproval bool
	FullRoot        bool
	// Transport is loopback (plain HTTP, loopback-only) or mtls (HTTPS with a
	// required client certificate). Empty keeps loopback.
	Transport string
	// Advertise is the origin Hello reports when it differs from Listen:
	// "host:port" or an http(s):// URL. It is required for an mTLS wildcard
	// bind and must not change the socket the listener actually opens.
	Advertise string
	// CertFile/KeyFile are the server keypair for Transport=mtls.
	CertFile string
	KeyFile  string
	// ClientCAFile is the CA the panel's client certificate must chain to.
	ClientCAFile string
}

// APIServer is the agent's loopback HTTP API. Create it with NewAPIServer, then
// Start before agent.Run so Hello can report the real address.
type APIServer struct {
	agent *Agent
	log   *slog.Logger
	now   func() time.Time

	auth      *apiAuth
	startedAt time.Time
	listen    string
	advertise string
	transport string
	tls       *tls.Config
	// tlsLoader is the material the listener serves; ReloadTLS forces a re-read
	// and getConfigForClient consults it per handshake. Nil for loopback.
	tlsLoader *tlsreload.Reloader
	// inv is the 10s inventory cache (§8.2), one per listener so two servers
	// in one process never share a revision or another node's snapshot.
	inv *inventoryCache
	// pol is the file/log allowlist; nil (503 file_not_wired) without a usable root.
	pol *policy.Policy
	// polManaged is the same allowlist without FullRoot. It is the policy a
	// read-only client JWT acts under: FullRoot is the local administrator's
	// capability, not every authenticated client's (M-1). Nil when the server
	// did not opt into FullRoot.
	polManaged *policy.Policy
	fullRoot   bool
	// pipe is the only writer of user files; tr owns the recovery store. Both
	// are nil without a usable root: writes 503, reads keep working.
	pipe *pipeline.Pipeline
	tr   *trash.Store
	// uploads is the chunked-upload staging manager; nil (no data root or no
	// node database) answers 503 upload_unavailable while the synchronous
	// upload keeps working.
	uploads   *uploadManager
	db        *store.DB          // agent database: approval_consumed (§4.6.1)
	apps      *appstorerepo.Repo // installed-app ledger; nil answers 503 apps_unavailable
	appIndex  *index.Manager     // signed app index; nil (no data root) answers the unconfigured status
	cron      *cronrepo.Repo     // scheduled tasks; nil answers 503 cron_unavailable
	dbrepo    *databaserepo.Repo // database registry; nil answers 503 database_unavailable
	dbsecrets *databaseSecrets   // server admin DSNs; nil (no absolute data root) refuses a DSN
	// approval verifies and consumes write approval tokens; nil without an agent
	// database (writes 503). The panel key loads lazily.
	approval   *approvalVerifier
	certIssuer certIssuer    // issues certificates; nil falls back to agent.site
	system     *agentService // host service/process backend; nil answers 503 system_unavailable
	redis      redisManager  // local Redis backend; nil answers 503 redis_unavailable
	docker     dockerManager // local Docker backend; nil answers 503 docker_unavailable
	// dockerLogPing overrides the 15s log-stream keepalive; tests shorten it.
	// Zero keeps the documented interval.
	dockerLogPing     time.Duration
	security          securityServices         // firewall + ssh; a nil member answers 503 security_unavailable
	firewallInventory firewallInventoryService // P13-1 read-only four-backend inventory; nil answers 503
	firewallRules     firewallRulesService     // P13-2 fixed-argv rule CRUD; nil answers 503
	firewallState     *firewallStateStore      // P13-3 management mode and last save; nil keeps auto
	tickets           *terminalTicketStore     // P4a-10 one-time WS tickets
	logLife           *loglife.Manager
	backups           *selfbackup.Service
	terminals         terminalBackend // P4a-10 WS bridge; default a.terminals, nil -> 503
	mu                sync.Mutex
	ln                net.Listener
	srv               *http.Server
}

// NewAPIServer loads the bearer token and prepares the handler without binding;
// a token that cannot authenticate is a startup error, not a warning.
func NewAPIServer(a *Agent, o APIOptions) (*APIServer, error) {
	if a == nil {
		return nil, errors.New("agent api: nil agent")
	}
	listen := strings.TrimSpace(o.Listen)
	if listen == "" {
		listen = apiListenDefault
	}
	transport, advertise, tlsMat, err := apiServerTransport(listen, o)
	if err != nil {
		return nil, err
	}
	tlsCfg, tlsLoader := apiTLSConfig(tlsMat)
	log := o.Logger
	if log == nil {
		log = a.log
	}
	if log == nil {
		log = slog.Default()
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	auth, err := newAPIServerAuth(a, o, log, now)
	if err != nil {
		return nil, err
	}
	firewallInventory, firewallRules, firewallState := newAgentFirewallServices(a, now)
	s := &APIServer{
		agent: a,
		log:   log,
		now:   now,
		auth:  auth, startedAt: now().UTC(),
		fullRoot:  o.FullRoot,
		listen:    listen,
		advertise: advertise,
		transport: transport,
		tls:       tlsCfg, tlsLoader: tlsLoader,
		inv: newInventoryCache(now),
		db:  o.DB, system: newAgentService(a.opts.ProcRoot), redis: a.redisManager(), docker: a.dockerManager(),
		security: newSecurityServices(a), firewallInventory: firewallInventory,
		firewallRules: firewallRules, firewallState: firewallState,
		apps: newAppStore(o.DB, a.NodeID(), now), cron: newCronRepo(o.DB, a.NodeID(), now), dbrepo: newDatabaseRepo(o.DB, a.NodeID(), now), appIndex: newAppIndexManager(a, log),
		logLife: o.LogLifecycle, backups: o.PanelBackups, tickets: newTerminalTicketStore(now), terminals: a.terminals,
	}
	wireTLSReload(tlsCfg, s)
	s.approval = newApprovalVerifier(a, o, now, log)
	s.wireConfiguredRoot(a)
	s.srv = &http.Server{
		Handler:           s,
		TLSConfig:         tlsCfg,
		ReadHeaderTimeout: apiReadHeaderTimeout,
		ReadTimeout:       apiRequestTimeout,
		WriteTimeout:      apiRequestTimeout,
		IdleTimeout:       apiIdleTimeout,
		MaxHeaderBytes:    apiMaxHeaderBytes,
	}
	return s, nil
}

// Start binds the listener and serves in the background. A bind failure is a
// startup failure: the caller must not run the agent and pretend the API is up,
// because the panel would then call an address nobody answers.
func (s *APIServer) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln != nil {
		return errors.New("agent api: already listening")
	}
	ln, err := net.Listen("tcp", s.listen)
	if err != nil {
		return fmt.Errorf("agent api listen %s: %w", s.listen, err)
	}
	// Second check, after the kernel picked the real address: a hostname that
	// resolves to a routable address must not slip through config validation.
	if err := checkAPIAddr(ln.Addr(), s.transport); err != nil {
		ln.Close()
		return err
	}
	ln = s.wrapListener(ln)
	s.ln = ln
	s.uploads.start()
	rt.Go("agent.api.serve", func(context.Context) {
		if err := s.srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.log.Error("agent HTTP API stopped", "err", err)
		}
	})
	return nil
}

// Addr is the bound host:port, or "" before Start. The caller turns it into the
// base URL Hello reports.
func (s *APIServer) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln == nil {
		return ""
	}
	return s.ln.Addr().String()
}

// Shutdown stops accepting connections and waits for in-flight handlers until
// ctx expires. Calling it twice is safe (the second call is a no-op).
func (s *APIServer) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	srv := s.srv
	s.mu.Unlock()
	if srv == nil {
		return nil
	}
	s.uploads.stopLoop()
	return srv.Shutdown(ctx)
}

// ServeHTTP is the whole router. Authentication precedes routing so an unknown
// path is indistinguishable, except GET /v1/terminal which spends a ticket.
func (s *APIServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rid := requestID(r)
	r.Header.Set("X-Request-Id", rid)
	w.Header().Set("X-Request-Id", rid)
	defer s.log.Debug("agent api", "method", r.Method, "path", r.URL.Path, "request_id", rid)
	if r.URL.Path == apiPathTerminalWS { // ticket, not bearer: browser WS has no header
		s.handleTerminalWS(w, r, rid)
		return
	}

	// The file write body has its own 4 MiB bound; everything else keeps the 1 MiB
	// JSON limit. Checking before auth means an oversized probe gets 413 without
	// revealing whether a path exists.
	if r.ContentLength > maxRequestBytes && !isFileContentWrite(r) && !isRedisLargeWrite(r) {
		writeAPIError(w, http.StatusRequestEntityTooLarge, "payload_too_large",
			"request body exceeds the agent limit", rid)
		return
	}
	ident, code, msg := s.auth.authenticate(r)
	if code != "" {
		s.log.Warn("agent api auth rejected", "code", code, "remote", r.RemoteAddr, "request_id", rid)
		writeAPIError(w, http.StatusUnauthorized, code, msg, rid)
		return
	}
	r = r.WithContext(withAPIIdentity(r.Context(), ident))
	// A JWT client is read-only (P5b): every method other than a safe read is
	// refused before routing, so no write endpoint can be reached by accident.
	if ident.Auth == "jwt" {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			writeAPIErrorDetails(w, http.StatusForbidden, "scope_denied", "read-only client", rid,
				map[string]any{"reason": "read_only_client"})
			return
		}
	}

	s.routeAudited(w, r, rid)
}

// route dispatches after authentication. The site, file and log surfaces are
// their own helpers so this function stays inside the architecture budget.
func (s *APIServer) route(w http.ResponseWriter, r *http.Request, rid string) {
	switch r.URL.Path {
	case apiPathHealth:
		if !requireGET(w, r, rid) {
			return
		}
		s.handleHealth(w, rid)
	case apiPathCapabilities:
		if !requireGET(w, r, rid) {
			return
		}
		s.handleCapabilities(w, r, rid)
	case apiPathInventory:
		if !requireGET(w, r, rid) {
			return
		}
		s.handleInventory(w, r, rid)
	case apiPathTerminalTickets:
		s.routeTerminalTicket(w, r, rid)
	case apiPathFilesDownload:
		if requireGET(w, r, rid) {
			s.handleFileDownload(w, r, rid)
		}
	default:
		if s.routeJobs(w, r, rid) || s.routeSites(w, r, rid) || s.routeApps(w, r, rid) || s.routeSystem(w, r, rid) || s.routeRedis(w, r, rid) || s.routeDocker(w, r, rid) || s.routeSecurity(w, r, rid) || s.routeFirewallInventory(w, r, rid) || s.routeNet(w, r, rid) || s.routeCmd(w, r, rid) || s.routeCron(w, r, rid) || s.routeDatabase(w, r, rid) || s.routeAIAttachments(w, r, rid) {
			return
		}
		if !s.routeClientKeys(w, r, rid) && !s.routeFilesLogs(w, r, rid) {
			writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
		}
	}
}

// requireGET answers 405 for a write method: the path exists, the method does not.
func requireGET(w http.ResponseWriter, r *http.Request, rid string) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	w.Header().Set("Allow", http.MethodGet)
	writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed",
		"only GET is supported here", rid)
	return false
}

// writeAPIJSON writes one envelope; HTML escaping is off and a newline is appended.
func writeAPIJSON(w http.ResponseWriter, status int, env agentapi.Envelope) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(env)
}

// writeAPIError is the single failure path: same envelope, code from §5.4.
func writeAPIError(w http.ResponseWriter, status int, code, msg, rid string) {
	writeAPIJSON(w, status, agentapi.Envelope{
		Error:     &agentapi.Error{Code: code, Message: msg, RequestID: rid},
		RequestID: rid,
	})
}

// SetAPIAddr records the base URL the HTTP API reports: the configured
// advertise origin when set, otherwise "scheme://bound-host:port". It is called
// once, before Run, so Hello carries a dialable address rather than 0.0.0.0.
func (a *Agent) SetAPIAddr(addr string) { a.apiAddr.Store(addr) }

// APIAddr is the base URL reported in Hello; empty when the listener is off or
// when only the constructor default from Options.APIAddr is known.
func (a *Agent) APIAddr() string {
	if v, ok := a.apiAddr.Load().(string); ok && v != "" {
		return v
	}
	return a.opts.APIAddr
}

// Snapshot is the current host state. The HTTP surface reads it through the
// agent instead of touching the collector, so inventory (P1-3) can be added
// without exporting the collector.
func (a *Agent) Snapshot() protocol.Snapshot { return a.col.Snapshot() }
