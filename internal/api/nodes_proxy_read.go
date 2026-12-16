package api

// The generic agent read proxy and its per-route budgets. It was split from
// nodes_proxy.go when the Docker policy gate pushed that file over the
// architecture budget; the mount table and the file writes stay there.

import (
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
)

// handleAgentRead proxies one agent read and delegates a mutation to its write
// handler. Failure mapping is inventory's (§14.6): 404, 409, 503, 504 or 502.
func (o Options) handleAgentRead(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !o.fileReadAllowed(w, r, kind) {
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			o.dispatchAgentKindWrite(w, r, kind)
			return
		}
		// The Docker policy runs before node resolution for the disabled and
		// admin halves, and after it for the container allowlist (which needs an
		// inspect through the resolved node).
		if !o.dockerReadGate(w, r, kind) {
			return
		}
		id, addr, status, code, msg := o.agentReadNode(r)
		if code != "" {
			writeError(w, status, code, msg)
			return
		}
		if !o.dockerContainerReadAllowed(w, r, id, addr) {
			return
		}
		agentPath := agentReadProxyPath(kind, r, "/v1/"+kind)
		ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
		resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
			Method:   r.Method,
			NodeID:   id,
			Path:     agentPath,
			RawQuery: r.URL.RawQuery,
			Header:   forwardAgentHeaders(r.Header, agentReadHeaders),
			Timeout:  agentReadTimeout(kind, r),
		})
		if err != nil {
			o.writeInventoryFailure(w, err)
			return
		}
		o.writeAgentReadResponse(w, r, id, resp)
	}
}

// dockerReadTimeout is the budget of a Docker read the agent bounds with the
// 20s default action context (dockerctl.Timeout): the panel has to outlast it,
// or a daemon that is merely slow turns into a 504 while the agent would still
// have answered. Only the Docker kinds get it; other reads keep the 5s default.
const dockerReadTimeout = 22 * time.Second

// agentReadTimeout is the per-route read budget. Most reads are one bounded
// daemon call and keep the 5s default; a container or compose log snapshot and
// a container stats sample get the agent's own 30s budget plus one margin, so
// the 5s default cannot turn a slow answer into a misleading 504.
func agentReadTimeout(kind string, r *http.Request) time.Duration {
	switch kind {
	case "containers":
		if strings.HasSuffix(r.URL.Path, "/logs") || strings.HasSuffix(r.URL.Path, "/stats") {
			return 35 * time.Second
		}
	case "compose":
		if strings.HasSuffix(r.URL.Path, "/logs") {
			return 35 * time.Second
		}
	case "firewall":
		// One inventory can run a dozen fixed reads across four backends; 20s
		// leaves room without turning a hung binary into a 5s false timeout.
		return 20 * time.Second
	case "docker":
		// P10 T4: the batch stats route bounds itself at 8s; 12s leaves one
		// margin without turning a broken daemon into a 30s hang.
		if strings.HasSuffix(r.URL.Path, "/stats") {
			return 12 * time.Second
		}
	}
	if dockerV1Kind(kind) {
		return dockerReadTimeout
	}
	return 0
}

// dispatchAgentKindWrite routes one non-read method to the handler that owns
// that kind's exact write contract. A kind without a write surface is a 405,
// never a buffered read.
func (o Options) dispatchAgentKindWrite(w http.ResponseWriter, r *http.Request, kind string) {
	switch kind {
	case "files":
		o.handleAgentWrite(w, r)
	case "apps":
		o.handleAgentAppWrite(w, r)
	case "sites":
		o.handleAgentSiteWrite(w, r)
	case "jobs":
		o.handleAgentJobsWrite(w, r)
	case "services":
		o.handleAgentServiceWrite(w, r)
	case "processes":
		o.handleAgentProcessKill(w, r)
	case "images":
		o.handleAgentImagesWrite(w, r)
	case "containers", "docker": // docker: only the host install POST writes
		o.handleAgentDockerWrite(w, r)
	case "compose":
		o.handleAgentComposeWrite(w, r)
	case "networks", "volumes":
		o.handleAgentDockerObjectsWrite(w, r, kind)
	case "security":
		o.handleAgentSecurityWrite(w, r)
	case "firewall":
		o.handleAgentFirewallWrite(w, r)
	case "cron":
		o.handleAgentCronWrite(w, r)
	case "database":
		o.handleAgentDatabaseMutation(w, r)
	case "redis":
		o.handleAgentRedisWrite(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only GET and HEAD are proxied")
	}
}
