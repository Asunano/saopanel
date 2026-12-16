package api

// P4a-7b: the Docker image read/write surface. The reads are the generic agent
// read proxy (nodes_proxy.go) with "images", "networks" and "volumes" in
// agentReadKinds; this file owns the four image mutations, so a tag, pull,
// removal or prune can never turn into a buffered read.
//
// The agent checks the approval tool and risk class against its own route
// (agent-api §9.9), so the shapes here are exact: tagging is docker.image
// (write), a pull is docker.image.pull (write), a removal is docker.image.remove
// (destructive) and repeats the path's reference in ?confirm=, and prune is
// docker.image.prune (destructive) with the fixed literal prune. Everything else
// is a 405, never a forward for the agent to reject.
//
// A reference is one path segment that may carry an escaped slash
// (nginx%2Fapp:1.27) or a literal one (nginx/app:1.27); the agent unescapes the
// whole remainder of its path, so the panel hands it back decoded and lets
// url.URL escape the target once. "tag", "pull" and "prune" are reserved action
// words, exactly as they are on the agent, so they are never removed as a
// reference.

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

const (
	// agentImagesBase is the agent image collection shared by the read and the
	// four writes.
	agentImagesBase = "/v1/images"
	// agentDockerImageTagTool is the approval id of POST /v1/images/tag. It adds
	// a local reference, so the agent checks a write.
	agentDockerImageTagTool = "docker.image"
	// agentDockerImagePullTool is the approval id of POST /v1/images/pull. The
	// agent runs the pull inline, so the token is a write.
	agentDockerImagePullTool = "docker.image.pull"
	// agentDockerImageRemoveTool is the removal's destructive id. The claims
	// must repeat the tool verbatim.
	agentDockerImageRemoveTool = "docker.image.remove"
	// agentDockerImagePruneTool is prune's destructive id; its confirm is the
	// literal "prune", not a target reference.
	agentDockerImagePruneTool = "docker.image.prune"
	// agentImageActionTag, agentImageActionPull and agentImageActionPrune are
	// the words the agent claims before its item route, so they are never image
	// references.
	agentImageActionTag   = "tag"
	agentImageActionPull  = "pull"
	agentImageActionPrune = "prune"
	// agentDockerImagePullTimeout is the synchronous pull's budget. The agent
	// runs the pull inline (the async triple is nodes_docker_pull.go), so the
	// answer arrives after the layers are downloaded: 2 min is the agent's own
	// pull budget (dockerctl.Timeout). The agent's HTTP WriteTimeout (30s) is
	// the binding ceiling today; past it a pull needs the async start/status
	// route, not a longer panel socket.
	agentDockerImagePullTimeout = 2 * time.Minute
)

// The image writes each get the agent's own daemon budget plus the shared
// margin; only a pull needs a hand-written value because it runs inline.
var (
	agentDockerImageRemoveTimeout = dockerctl.Timeout(protocol.DockerActionImageRemove) + dockerAgentWriteMargin
	agentDockerImagePruneTimeout  = dockerctl.Timeout(protocol.DockerActionPrune) + dockerAgentWriteMargin
	agentDockerImageTagTimeout    = dockerctl.Timeout(protocol.DockerActionImageTag) + dockerAgentWriteMargin
)

// handleAgentImagesWrite proxies the image writes. Node resolution and failure
// mapping are the read proxy's; this adds the exact route table and the 4 MiB
// body bound for the POSTs.
//
// A removal has no body: its typed confirmation travels in ?confirm=, which is
// forwarded untouched and covered by the approval hash through the request
// target. The agent compares it to the path's reference; a missing or wrong
// value stays the agent's 422 instead of a second panel policy. Prune's confirm
// is the fixed literal and its optional all= is forwarded for the agent to
// refuse (dockerctl prunes only dangling images).
func (o Options) handleAgentImagesWrite(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	agentPath, route, ok := agentDockerImageWritePath(r)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only the documented Docker image write endpoints are proxied")
		return
	}
	if !o.dockerEnabledGate(w) {
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	var body []byte
	if r.Method == http.MethodPost {
		body, ok = readAgentWriteBody(w, r)
		if !ok {
			return
		}
		if agentPath == agentImagesBase+"/"+agentImageActionPull {
			// P10 T3: the sync pull takes the same optional credential as the
			// async start. A public image with no matching row is unchanged.
			body, ok = o.injectPullCredential(w, r, body)
			if !ok {
				return
			}
		}
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method:    r.Method,
		NodeID:    id,
		Path:      agentPath,
		RawQuery:  r.URL.RawQuery,
		Header:    forwardAgentHeaders(r.Header, agentWriteHeaders),
		Timeout:   route.timeout,
		BodyBytes: body,
		Approval: &bff.ApprovalRequest{
			NodeID: id, Tool: route.tool, Risk: route.risk, Actor: agentWriteActor(r),
		},
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

// agentDockerImageWritePath rebuilds the agent path and checks the exact
// method/path pair. Four shapes exist: POST /v1/images/tag, POST
// /v1/images/pull, POST /v1/images/prune and DELETE /v1/images/{ref}. The
// collection itself, a trailing slash, an empty segment, a dot segment or a
// deeper action path names no documented write and answers 405.
func agentDockerImageWritePath(r *http.Request) (string, dockerWriteRoute, bool) {
	rest := chi.URLParam(r, "*")
	if rest == "" {
		return "", dockerWriteRoute{}, false
	}
	ref, ok := agentDockerImageRef(rest, r.URL.RawPath != "")
	if !ok {
		return "", dockerWriteRoute{}, false
	}
	switch {
	case ref == agentImageActionTag && r.Method == http.MethodPost:
		return agentImagesBase + "/" + agentImageActionTag, dockerWriteRoute{
			agentDockerWrite: agentDockerWrite{agentDockerImageTagTool, bff.ApprovalRiskWrite},
			timeout:          agentDockerImageTagTimeout,
		}, true
	case ref == agentImageActionPull && r.Method == http.MethodPost:
		return agentImagesBase + "/" + agentImageActionPull, dockerWriteRoute{
			agentDockerWrite: agentDockerWrite{agentDockerImagePullTool, bff.ApprovalRiskWrite},
			timeout:          agentDockerImagePullTimeout,
		}, true
	case ref == agentImageActionPrune && r.Method == http.MethodPost:
		return agentImagesBase + "/" + agentImageActionPrune, dockerWriteRoute{
			agentDockerWrite: agentDockerWrite{agentDockerImagePruneTool, bff.ApprovalRiskDestructive},
			timeout:          agentDockerImagePruneTimeout,
		}, true
	case r.Method == http.MethodDelete && !agentDockerImageActionWord(ref):
		return agentImagesBase + "/" + ref, dockerWriteRoute{
			agentDockerWrite: agentDockerWrite{agentDockerImageRemoveTool, bff.ApprovalRiskDestructive},
			timeout:          agentDockerImageRemoveTimeout,
		}, true
	default:
		return "", dockerWriteRoute{}, false
	}
}

// agentDockerImageActionWord reports whether the reference is one of the
// agent's reserved action paths. A removal cannot target them, because the
// agent claims /v1/images/tag, /v1/images/pull and /v1/images/prune before its
// item route.
func agentDockerImageActionWord(ref string) bool {
	return ref == agentImageActionTag || ref == agentImageActionPull ||
		ref == agentImageActionPrune
}

// agentDockerImageRef decodes the one path segment naming an image. chi hands
// back the escaped path when the request's RawPath is set (for example %2F or
// %3A) and the decoded path otherwise, so unescaping only in the first case
// decodes exactly once. A decoded slash stays part of the reference: a registry
// repository name is allowed to contain one. An empty segment, a dot segment or
// a backslash, query or fragment would let the agent walk a parent path or a
// different route, so they are refused before an approval is minted.
func agentDockerImageRef(segment string, escaped bool) (string, bool) {
	ref := segment
	if escaped {
		decoded, err := url.PathUnescape(segment)
		if err != nil {
			return "", false
		}
		ref = decoded
	}
	if strings.TrimSpace(ref) == "" || strings.ContainsAny(ref, "\\?#") {
		return "", false
	}
	for _, part := range strings.Split(ref, "/") {
		if part == "" || part == "." || part == ".." {
			return "", false
		}
	}
	return ref, true
}
