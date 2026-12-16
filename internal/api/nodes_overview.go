package api

// P8 direct-mode read-only overview. A direct node's browser entry is panel B,
// and the master has no agent credential for it, so the master's roster shows
// the node offline. This route closes the display gap without creating a
// panel-to-panel secret: it reuses the current master session cookie against
// B's own /api/nodes. The cookie is accepted only when A and B share the panel
// database (users/sessions are global there). Separate databases answer 401/403
// and this route fails closed with a typed 503; it never invents a credential
// and never proxies a write.
//
// The target is admin-set public_url, not a request parameter. The URL is
// re-validated at request time (http/https, no userinfo/query/fragment), the
// redirect is refused rather than followed, and the dial resolves and checks
// every address so a DNS answer cannot turn this into a metadata request.

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"saopanel/internal/auth"
	"saopanel/internal/core/nodehub"
	"saopanel/pkg/protocol"
)

const (
	// overviewResponseMax bounds the decoded secondary-panel body. The selected
	// view is tiny, but B's /api/nodes carries every node snapshot; 1 MiB is
	// enough for a large roster and small enough to reject a hostile stream.
	overviewResponseMax = 1 << 20
	// overviewDefaultTimeout bounds the whole B request. A hung secondary panel
	// must not hold a master request open.
	overviewDefaultTimeout = 5 * time.Second
	overviewUserAgent      = "saopanel-direct-overview/1"
)

// nodeOverviewSource is the read half of the hub this route needs. It is
// deliberately separate from NodeAdmin: an overview is a read, and a build
// without the registry still answers 503 instead of pretending.
type nodeOverviewSource interface {
	View(id string) (nodehub.NodeView, bool)
}

// secondaryNodesResponse is the subset of B's GET /api/nodes this route reads.
// It is a local struct, not B's handler type, so a future B response cannot
// silently widen what reaches the master browser.
type secondaryNodesResponse struct {
	Nodes           []nodehub.NodeView `json:"nodes"`
	OfflineAfterSec int                `json:"offline_after_sec"`
	HomeNodeID      string             `json:"home_node_id"`
}

// nodeOverviewNode is the selected node as B reports it. It intentionally
// omits public_url, credentials, writer leases and snapshots: the master
// already owns the row, and a status/count view does not need B's secrets.
type nodeOverviewNode struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Hostname     string  `json:"hostname"`
	Status       string  `json:"status"`
	Presence     string  `json:"presence"`
	Lifecycle    string  `json:"lifecycle"`
	OS           string  `json:"os"`
	Arch         string  `json:"arch"`
	AgentVersion string  `json:"agent_version"`
	LastSeenSec  float64 `json:"last_seen_sec"`
	Home         bool    `json:"home"`
}

// nodeOverviewHealth says whether B answered and accepted the master session.
// "ok" is the only successful status; errors are HTTP failures instead.
type nodeOverviewHealth struct {
	Reachable       bool   `json:"reachable"`
	Authenticated   bool   `json:"authenticated"`
	Status          string `json:"status"`
	Source          string `json:"source"`
	CheckedAt       string `json:"checked_at"`
	OfflineAfterSec int    `json:"offline_after_sec"`
	HomeNodeID      string `json:"home_node_id,omitempty"`
}

type nodeOverviewCounts struct {
	Nodes   int `json:"nodes"`
	Online  int `json:"online"`
	Offline int `json:"offline"`
}

type nodeOverviewResponse struct {
	Node   nodeOverviewNode   `json:"node"`
	Health nodeOverviewHealth `json:"health"`
	Counts nodeOverviewCounts `json:"counts"`
}

// overviewFailure is a typed handler error. Its status is the master's answer,
// never B's: a B 401 must not log the browser out of the master.
type overviewFailure struct {
	status  int
	code    string
	message string
}

func (f *overviewFailure) write(w http.ResponseWriter) {
	writeError(w, f.status, f.code, f.message)
}

func failOverview(status int, code, message string) *overviewFailure {
	return &overviewFailure{status: status, code: code, message: message}
}

// handleNodeOverview is GET /api/nodes/{id}/overview. The route is mounted
// behind requireAdminSession, so the cookie it forwards is an interactive
// administrator session, not a script key.
func (o Options) handleNodeOverview(w http.ResponseWriter, r *http.Request) {
	// The body can describe another panel's roster; never let a shared cache
	// retain it, including the typed failures.
	w.Header().Set("Cache-Control", "no-store")
	id, base, failure := o.overviewTarget(r)
	if failure != nil {
		failure.write(w)
		return
	}
	cookie, err := r.Cookie(auth.SessionCookie)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		// DevMode and a deployment without auth reach here without a cookie.
		// A shared-DB overview needs the actual session; synthesizing one would
		// be the panel-to-panel secret this slice deliberately does not add.
		writeError(w, http.StatusServiceUnavailable, "overview_session_unavailable",
			"a current panel session is required for the direct overview")
		return
	}
	nodes, failure := o.fetchSecondaryNodes(r.Context(), base, cookie.Value)
	if failure != nil {
		failure.write(w)
		return
	}
	selected, ok := secondaryNodeByID(nodes.Nodes, id)
	if !ok {
		writeError(w, http.StatusBadGateway, "secondary_panel_node_not_found",
			"the secondary panel answered but did not list this node")
		return
	}
	writeJSON(w, http.StatusOK, nodeOverviewResponse{
		Node: overviewNodeView(selected),
		Health: nodeOverviewHealth{
			Reachable:       true,
			Authenticated:   true,
			Status:          "ok",
			Source:          "secondary_panel",
			CheckedAt:       time.Now().UTC().Format(time.RFC3339),
			OfflineAfterSec: nodes.OfflineAfterSec,
			HomeNodeID:      nodes.HomeNodeID,
		},
		Counts: overviewCounts(nodes.Nodes),
	})
}

// overviewTarget resolves the path node and its admin-set direct URL. It is the
// whole "can this request have an overview" policy, kept out of the handler so
// each function stays readable under the architecture limit.
func (o Options) overviewTarget(r *http.Request) (string, *url.URL, *overviewFailure) {
	id, err := protocol.NormalizeNodeID(chi.URLParam(r, "id"))
	if err != nil {
		return "", nil, failOverview(http.StatusNotFound, "node_not_found", "no such node")
	}
	src, ok := o.Nodes.(nodeOverviewSource)
	if !ok {
		return "", nil, failOverview(http.StatusServiceUnavailable,
			"internal", "the node registry is not wired")
	}
	node, ok := src.View(id)
	if !ok || node.Lifecycle == "retired" || node.Lifecycle == "revoked" {
		return "", nil, failOverview(http.StatusNotFound, "node_not_found", "no such node")
	}
	if node.EntryMode != nodehub.EntryModeDirect {
		return "", nil, failOverview(http.StatusConflict, "overview_requires_direct",
			"direct overview is available only for a node with entry_mode=direct")
	}
	if strings.TrimSpace(node.PublicURL) == "" {
		return "", nil, failOverview(http.StatusConflict, "overview_public_url_missing",
			"this direct node has no public_url; set the secondary panel URL first")
	}
	base, failure := overviewBaseURL(node.PublicURL)
	return id, base, failure
}

// overviewBaseURL re-applies the entry-mode policy at request time and appends
// B's /api/nodes. A path prefix is preserved; a query, fragment or userinfo is
// already refused by validatePublicURL. Metadata hostnames are refused before
// DNS, and the dial guard repeats the address check after resolution.
func overviewBaseURL(raw string) (*url.URL, *overviewFailure) {
	canonical, code, message := validatePublicURL(raw)
	if code != "" {
		return nil, failOverview(http.StatusBadGateway, "secondary_panel_url_invalid",
			"public_url must be an absolute http(s) URL without credentials: "+message)
	}
	u, err := url.Parse(canonical)
	if err != nil || u.Host == "" {
		return nil, failOverview(http.StatusBadGateway, "secondary_panel_url_invalid",
			"public_url must be an absolute http(s) URL")
	}
	host := u.Hostname()
	if isOverviewMetadataHost(host) {
		return nil, failOverview(http.StatusBadGateway, "secondary_panel_url_invalid",
			"public_url points at a metadata endpoint, which is forbidden")
	}
	if err := overviewLiteralIPError(host); err != nil {
		return nil, failOverview(http.StatusBadGateway, "secondary_panel_url_invalid",
			"public_url points at an address the overview may not reach: "+err.Error())
	}
	u.Path = path.Join("/", u.Path, "api", "nodes")
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	return u, nil
}

// fetchSecondaryNodes is the only outbound call. It sets exactly one credential
// header (the session cookie) and one Accept header; no Authorization, CSRF,
// Origin, approval token or forwarding header crosses the panel boundary.
func (o Options) fetchSecondaryNodes(ctx context.Context, base *url.URL,
	session string) (secondaryNodesResponse, *overviewFailure) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base.String(), nil)
	if err != nil {
		return secondaryNodesResponse{}, failOverview(http.StatusBadGateway,
			"secondary_panel_request_failed", "cannot build the secondary panel request")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cookie", auth.SessionCookie+"="+session)
	req.Header.Set("User-Agent", overviewUserAgent)

	resp, err := o.overviewClient().Do(req)
	if err != nil {
		if overviewTimedOut(err) {
			return secondaryNodesResponse{}, failOverview(http.StatusGatewayTimeout,
				"secondary_panel_timeout", "the secondary panel did not answer in time")
		}
		return secondaryNodesResponse{}, failOverview(http.StatusBadGateway,
			"secondary_panel_request_failed", "the secondary panel request failed")
	}
	defer resp.Body.Close()

	if failure := overviewStatusFailure(resp.StatusCode); failure != nil {
		return secondaryNodesResponse{}, failure
	}
	if !overviewJSONContentType(resp.Header.Get("Content-Type")) {
		return secondaryNodesResponse{}, failOverview(http.StatusBadGateway,
			"secondary_panel_response_invalid", "the secondary panel did not answer with JSON")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, overviewResponseMax+1))
	if err != nil {
		if overviewTimedOut(err) {
			return secondaryNodesResponse{}, failOverview(http.StatusGatewayTimeout,
				"secondary_panel_timeout", "the secondary panel did not answer in time")
		}
		return secondaryNodesResponse{}, failOverview(http.StatusBadGateway,
			"secondary_panel_response_invalid", "cannot read the secondary panel response")
	}
	if len(body) > overviewResponseMax {
		return secondaryNodesResponse{}, failOverview(http.StatusBadGateway,
			"secondary_panel_response_too_large", "the secondary panel response exceeds the overview limit")
	}
	var payload secondaryNodesResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return secondaryNodesResponse{}, failOverview(http.StatusBadGateway,
			"secondary_panel_response_invalid", "the secondary panel response is not valid JSON")
	}
	if payload.OfflineAfterSec < 0 {
		payload.OfflineAfterSec = 0
	}
	return payload, nil
}

// overviewStatusFailure keeps B's status out of the master response. 401/403 is
// the fail-closed signal that the panels do not share users/sessions; 404 means
// B is too old or not a panel; redirects are refused because following one would
// move the already-attached cookie to a different host.
func overviewStatusFailure(status int) *overviewFailure {
	switch {
	case status == http.StatusOK:
		return nil
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return failOverview(http.StatusServiceUnavailable, "secondary_panel_auth_failed",
			"the secondary panel rejected this session; direct overview requires a shared panel database and auth key")
	case status == http.StatusNotFound:
		return failOverview(http.StatusBadGateway, "secondary_panel_overview_unavailable",
			"the secondary panel has no /api/nodes endpoint")
	case status >= 300 && status < 400:
		return failOverview(http.StatusBadGateway, "secondary_panel_redirected",
			"the secondary panel redirected the overview request")
	default:
		return failOverview(http.StatusBadGateway, "secondary_panel_unavailable",
			"the secondary panel answered with an error")
	}
}

func overviewJSONContentType(raw string) bool {
	mediaType, _, err := mime.ParseMediaType(raw)
	return err == nil && mediaType == "application/json"
}

func secondaryNodeByID(nodes []nodehub.NodeView, id string) (nodehub.NodeView, bool) {
	for _, n := range nodes {
		if n.ID == id {
			return n, true
		}
	}
	return nodehub.NodeView{}, false
}

func overviewNodeView(n nodehub.NodeView) nodeOverviewNode {
	return nodeOverviewNode{
		ID:           n.ID,
		Name:         n.Name,
		Hostname:     n.Hostname,
		Status:       n.Status,
		Presence:     n.Presence,
		Lifecycle:    n.Lifecycle,
		OS:           n.OS,
		Arch:         n.Arch,
		AgentVersion: n.AgentVersion,
		LastSeenSec:  n.LastSeenSec,
		Home:         n.Home,
	}
}

func overviewCounts(nodes []nodehub.NodeView) nodeOverviewCounts {
	counts := nodeOverviewCounts{Nodes: len(nodes)}
	for _, n := range nodes {
		status := n.Status
		if status == "" {
			status = n.Presence
		}
		if status == "online" {
			counts.Online++
		} else {
			counts.Offline++
		}
	}
	return counts
}
