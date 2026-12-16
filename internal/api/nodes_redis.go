package api

// Redis read-side proxy normalization. The panel proxies GET/HEAD
// /v1/redis/status, /v1/redis/keys, /v1/redis/keys/{key} and the backup reads
// through the generic agent read proxy (nodes_proxy.go, "redis" in
// agentReadKinds); the mutations and the streaming backup download are exact
// routes in nodes_redis_write.go.
//
// This file keeps the one read-side normalization Redis needs: a key segment is
// decoded exactly once before the BFF re-escapes it.

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"
)

const (
	// agentRedisBase is the agent domain root; the read proxy uses it.
	agentRedisBase = "/v1/redis"
	// agentRedisKeys is the key collection and the prefix of one key.
	agentRedisKeys = agentRedisBase + "/keys"
)

// agentReadProxyPath builds the agent read path from the panel wildcard. Redis
// needs one normalization: chi hands back the request's own escaping while the
// BFF escapes Path exactly once, so a still-escaped key would be looked up
// under its %XX spelling. Every other kind appends the wildcard unchanged.
func agentReadProxyPath(kind string, r *http.Request, agentBase string) string {
	if rest := chi.URLParam(r, "*"); rest != "" {
		agentBase += "/" + rest
	}
	if kind == "redis" {
		return redisAgentReadPath(r, agentBase)
	}
	return agentBase
}

// redisAgentReadPath decodes the key segment before the BFF escapes Path. chi
// returns the request's own escaping, so a key the browser sent as "user%3A1"
// would otherwise be looked up as "user%3A1" instead of "user:1". Only the key
// shape is rewritten; collections and unknown paths keep the generic path.
//
// A key containing "/" is still one logical key here (%2F survives the route
// match), but the BFF rebuilds the target from url.URL.Path, which cannot carry
// an encoded slash inside one segment: the agent sees two segments and answers
// 404. Supporting it needs bff.ProxyRequest to forward RawPath as well.
func redisAgentReadPath(r *http.Request, fallback string) string {
	rest, ok := agentRedisRest(r)
	if !ok || !strings.HasPrefix(rest, "keys/") {
		return fallback
	}
	key, ok := agentRedisKey(rest, r.URL.RawPath != "")
	if !ok {
		// The path names a key but not one segment (a raw slash, an empty
		// segment, a dot segment): answer the agent's 404 instead of
		// forwarding the escaped spelling, which could name a different key.
		return agentRedisKeys + "/"
	}
	return agentRedisKeys + "/" + key
}

// agentRedisRest is the part of the agent path chi matched after /v1/redis/.
// The router mounts both address shapes on the same wildcard, so this is also
// the exact text after the domain root in either shape.
func agentRedisRest(r *http.Request) (string, bool) {
	rest := chi.URLParam(r, "*")
	return rest, rest != ""
}

// agentRedisKey splits "keys/{key}" and returns the decoded key. chi hands back
// the escaped path when the request's RawPath is set (for example %2F or %3A)
// and the decoded path otherwise, so unescaping only in the first case decodes
// exactly once. A literal "%" key therefore stays literal instead of being
// read as the start of another escape.
func agentRedisKey(rest string, escaped bool) (string, bool) {
	const prefix = "keys/"
	if !strings.HasPrefix(rest, prefix) {
		return "", false
	}
	segment := strings.TrimPrefix(rest, prefix)
	if segment == "" || strings.Contains(segment, "/") {
		return "", false
	}
	key := segment
	if escaped {
		decoded, err := url.PathUnescape(segment)
		if err != nil {
			return "", false
		}
		key = decoded
	}
	if key == "" || !redisKeyHasNoDotSegment(key) {
		return "", false
	}
	return key, true
}

// redisKeyHasNoDotSegment rejects "." and ".." as any slash-separated part of
// the decoded key. A key such as "app/cache/1" is allowed, but "app/../secret"
// is not: the panel never turns a key into a parent path.
func redisKeyHasNoDotSegment(key string) bool {
	for _, segment := range strings.Split(key, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return true
}
