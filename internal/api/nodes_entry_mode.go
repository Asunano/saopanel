package api

// P8-4 entry mode is the user-entry choice on a node card: relay means the
// browser only talks to the master panel, direct points it at the secondary
// panel's own public URL. This file owns the HTTP surface and validation only.
// It deliberately never touches the agent control anchor, api_transport or the
// writer lease; the control anchor has its own operational-restart endpoint.
//
// P8-4b2b serves Relay-Panel on an independent Host: relay + relay_host is
// Relay-Panel and public_url is the proxy target, relay without a relay_host is
// Relay-Agent and clears public_url. A path prefix no longer exists, so a URL
// without a Host is not an entry.

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"saopanel/internal/core/nodehub"
)

// nodeEntryModeRequest is PUT /api/nodes/{id}/entry-mode. public_url is
// required for direct and for a relay with a relay_host (it is the proxy
// target); relay_host is required to mark Relay-Panel and is ignored for
// direct.
type nodeEntryModeRequest struct {
	Mode      string `json:"mode"`
	PublicURL string `json:"public_url"`
	RelayHost string `json:"relay_host"`
}

func (o Options) handleNodeEntryMode(w http.ResponseWriter, r *http.Request) {
	admin, ok := o.nodeAdmin()
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "internal", "node registry is not wired")
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	var req nodeEntryModeRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid_json", "invalid request body")
		return
	}
	mode, publicURL, relayHost, code, message := validateEntryModeRequest(req)
	if code != "" {
		writeError(w, http.StatusUnprocessableEntity, code, message)
		return
	}
	if err := admin.SetEntryMode(r.Context(), id, mode, publicURL, relayHost); err != nil {
		switch {
		case errors.Is(err, nodehub.ErrNodeNotFound):
			writeError(w, http.StatusNotFound, "node_not_found", "no such node")
		case errors.Is(err, nodehub.ErrInvalidEntryMode):
			writeError(w, http.StatusUnprocessableEntity, "invalid_entry_mode", `mode must be "relay" or "direct"`)
		case errors.Is(err, nodehub.ErrRelayHostConflict):
			writeError(w, http.StatusConflict, "relay_host_conflict",
				"another node already owns this relay_host")
		case errors.Is(err, nodehub.ErrRegistryDisabled):
			writeError(w, http.StatusServiceUnavailable, "internal", "node registry is not wired")
		default:
			writeError(w, http.StatusInternalServerError, "internal", "cannot set node entry mode")
		}
		return
	}
	view, _ := admin.View(id)
	emitNodeIdentityAudit(r, "node.entry_mode", map[string]any{
		"node_id":    id,
		"mode":       mode,
		"public_url": publicURL,
		"relay_host": relayHost,
	})
	writeJSON(w, http.StatusOK, nodeEnvelope{Node: view})
}

// validateEntryModeRequest returns the effective mode/public URL/relay_host or
// a stable error code.
//
//   - relay + relay_host: Relay-Panel. public_url is required and is the proxy
//     target; relay_host must be a bare DNS host (or host:port).
//   - relay without relay_host: Relay-Agent. public_url is cleared because a
//     URL alone no longer names an entry after the path proxy was removed.
//   - direct: public_url is required and relay_host is ignored (cleared), so a
//     stale Host cannot turn the master into a second entry.
func validateEntryModeRequest(req nodeEntryModeRequest) (mode, publicURL, relayHost, code, message string) {
	mode = strings.TrimSpace(req.Mode)
	switch mode {
	case "":
		return "", "", "", "entry_mode_required", "mode is required (relay or direct)"
	case nodehub.EntryModeRelay:
		host, code, message := validateOptionalRelayHost(req.RelayHost)
		if code != "" {
			return "", "", "", code, message
		}
		if host == "" {
			return nodehub.EntryModeRelay, "", "", "", ""
		}
		url, code, message := validatePublicURL(req.PublicURL)
		return nodehub.EntryModeRelay, url, host, code, message
	case nodehub.EntryModeDirect:
		url, code, message := validatePublicURL(req.PublicURL)
		return nodehub.EntryModeDirect, url, "", code, message
	default:
		return "", "", "", "invalid_entry_mode", `mode must be "relay" or "direct"`
	}
}

// validateOptionalRelayHost accepts the empty value (Relay-Agent) and otherwise
// returns the canonical lowercase host[:port]. Scheme, path, userinfo, query,
// fragment and whitespace are refused, and an IP address is not a DNS Host: the
// routing key is what the browser sends in Host, so it must be a name the
// deployment can point DNS and a certificate at.
func validateOptionalRelayHost(raw string) (string, string, string) {
	host, code, message := normalizeRelayHost(raw)
	return host, code, message
}

func normalizeRelayHost(raw string) (string, string, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", ""
	}
	if strings.ContainsAny(raw, "/\\@?# \t\r\n") {
		return "", "invalid_relay_host", "relay_host must be a bare DNS host or host:port"
	}
	host, port := raw, ""
	if i := strings.LastIndex(raw, ":"); i >= 0 {
		host, port = raw[:i], raw[i+1:]
		if strings.Contains(host, ":") || port == "" {
			return "", "invalid_relay_host", "relay_host must be a bare DNS host or host:port"
		}
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return "", "invalid_relay_host", "relay_host port must be between 1 and 65535"
		}
	}
	if !validRelayDNSHost(host) {
		return "", "invalid_relay_host", "relay_host must be a bare DNS host or host:port"
	}
	normalized := strings.ToLower(host)
	if port != "" {
		normalized += ":" + port
	}
	return normalized, "", ""
}

func validRelayDNSHost(host string) bool {
	if host == "" || len(host) > 253 || net.ParseIP(host) != nil {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !validDNSLabel(label) {
			return false
		}
	}
	return true
}

func validDNSLabel(label string) bool {
	if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	for i := 0; i < len(label); i++ {
		c := label[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' {
			continue
		}
		return false
	}
	return true
}

// validatePublicURL accepts only an absolute http(s) URL with a host. The
// deployment may put a reverse proxy or path prefix in front of a secondary
// panel, so a path is allowed; credentials are not (the URL is shown and
// audited, and a password in it would leak through both). A query or fragment
// is refused because a relay target cannot compose either safely with the
// inbound request's path/query.
func validatePublicURL(raw string) (string, string, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "public_url_required", "this entry requires public_url"
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", "invalid_public_url", "public_url must be an absolute http(s) URL"
	}
	if u.User != nil {
		return "", "invalid_public_url", "public_url must not contain credentials"
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", "invalid_public_url", "public_url must not contain a query or fragment"
	}
	return u.String(), "", ""
}

// relayPublicURL parses a stored public_url for the relay proxy. It re-applies
// the same policy at request time, so a row edited straight in the database
// cannot turn the proxy into a forwarder to an arbitrary scheme or host.
func relayPublicURL(raw string) (*url.URL, string, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, "relay_panel_unavailable",
			"this node has no secondary panel URL; set 转发 + 公开 URL to enable Relay-Panel"
	}
	canonical, code, message := validatePublicURL(raw)
	if code != "" {
		return nil, code, message
	}
	u, err := url.Parse(canonical)
	if err != nil {
		return nil, "invalid_public_url", "public_url must be an absolute http(s) URL"
	}
	return u, "", ""
}
