package agentcore

// P3d-3: POST /v1/sites/{id}/probe — the site's reachability, answered from the
// node that serves it.
//
// The verb is POST because the call makes a local HTTP request instead of
// reading a row, but the semantics are a read: nothing is written, no version
// moves and no approval token is spent (agent-api §9.2). It is therefore routed
// from api_sites.go straight to this handler, never through runWrite: the
// method/approval/idempotency pipeline exists for mutations, and a probe that
// carried a signed approval would tell the panel it changed something.
//
// The target is deliberate, and it is what the panel's old site module did: a
// loopback address plus the site's own primary domain as the Host header. DNS
// for a new domain usually is not pointed at the node yet, and the question is
// "did nginx pick my file up", not "is the internet reachable". The client
// keeps no connection alive, never follows a redirect (the 3xx is the answer)
// and gives up after three seconds: a hung vhost must not hold the agent's
// request budget.
//
// The site row is read through siterepo, the same repository every site write
// uses, so "no such site" is ErrNotFound and becomes the same 404 the read
// surface answers. An empty domain list is 422 domain_required: there is no
// Host header to send, and a probe against a guess would be a lie.

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"saopanel/internal/core/siterepo"
	"saopanel/pkg/agentapi"
)

const (
	// siteProbeTimeout is the whole local request's budget. Loopback answers in
	// milliseconds; three seconds is the ceiling that keeps a broken vhost from
	// becoming a slow endpoint (§2.6's synchronous budget stays untouched).
	siteProbeTimeout = 3 * time.Second
	// siteProbeAddr is the only host a probe talks to. The agent must not be
	// used to reach arbitrary addresses: the caller names a site, not a URL.
	siteProbeAddr = "127.0.0.1"
)

// SiteProbe is the answer to POST /v1/sites/{id}/probe (agent-api §9.2,
// OpenAPI SiteProbe). Status is whatever the site answered with, because "which
// code" is the diagnostic a caller wants; a transport failure has no status and
// carries Error instead. OK is the panel's own success rule (2xx/3xx), so a 502
// from the upstream is reported as not OK without hiding its number.
type SiteProbe struct {
	Status int    `json:"status"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
	TookMS int64  `json:"took_ms"`
}

// siteProbeHTTPClient is shared because every probe is independent: no cookie
// jar, no redirect, no keep-alive and no proxy from the environment. A proxy
// would answer for loopback, which is exactly the wrong answer.
var siteProbeHTTPClient = &http.Client{
	Timeout: siteProbeTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
	Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
}

// routeSiteProbe owns POST /v1/sites/{id}/probe. POST is the only method the
// route has: a GET probe would invite caching and would read like a resource
// read, while the answer depends on the live host. Any other method is the 405
// that names the one it accepts.
func (s *APIServer) routeSiteProbe(w http.ResponseWriter, r *http.Request, id, rid string) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, rid, http.MethodPost)
		return
	}
	s.handleSiteProbe(w, r, id, rid)
}

// handleSiteProbe answers the probe: 503 when the agent has no site store, 404
// for an unknown site, 422 for a site with no domain, then the probe itself.
// The probe's own failure (a refused connection, a timeout) is a 200 with
// ok:false and the error: the endpoint worked, the site did not.
func (s *APIServer) handleSiteProbe(w http.ResponseWriter, r *http.Request, id, rid string) {
	if !s.siteStoreReady(w, rid) {
		return
	}
	repo := siterepo.New(s.db.SQL(), s.agent.NodeID(), s.now)
	site, err := repo.GetSite(r.Context(), id)
	if err != nil {
		if errors.Is(err, siterepo.ErrNotFound) {
			writeSiteNotFound(w, rid)
			return
		}
		s.writeSiteStoreError(w, rid, "site probe lookup", err)
		return
	}
	// Domains are stored primary first (§7.6); the primary one is the name the
	// server block matches, so that is the Host header nginx must see.
	domain := ""
	if len(site.Domains) > 0 {
		domain = strings.TrimSpace(site.Domains[0])
	}
	if domain == "" {
		writeAPIError(w, http.StatusUnprocessableEntity, "domain_required",
			"the site has no domain to probe; set one first", rid)
		return
	}
	probe := probeSiteLoopback(r.Context(), site.Listen, domain)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: probe, RequestID: rid})
}

// probeSiteLoopback issues the one request and times it. A request that cannot
// even be built (a domain that cannot be a header value) is reported like a
// transport failure: no status and the reason, never a 500, because the site is
// what is broken, not the agent.
func probeSiteLoopback(ctx context.Context, listen int, domain string) SiteProbe {
	if listen <= 0 {
		listen = siterepo.DefaultListen
	}
	url := "http://" + net.JoinHostPort(siteProbeAddr, strconv.Itoa(listen)) + "/"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return SiteProbe{Error: err.Error()}
	}
	req.Host = domain
	started := time.Now()
	resp, err := siteProbeHTTPClient.Do(req)
	took := time.Since(started).Milliseconds()
	if err != nil {
		// The error names a local address, never the site's data; it is what
		// the operator needs to see ("connection refused" vs "timeout").
		return SiteProbe{Error: err.Error(), TookMS: took}
	}
	defer func() { _ = resp.Body.Close() }()
	return SiteProbe{
		Status: resp.StatusCode,
		OK:     resp.StatusCode >= 200 && resp.StatusCode < 400,
		TookMS: took,
	}
}
