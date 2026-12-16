package agentcore

// Network diagnostics (P2 WS-A): POST /v1/net/probe and GET /v1/net/dns.
//
// The probe route has read semantics under POST because it makes a live
// outbound check rather than reading a row, so it is an ExemptReadShaped route
// with no approval token. The target is validated before any connection is
// made: only cloud metadata endpoints are refused, while loopback, private and
// public addresses stay available to an administrator. Every resolved address
// is checked before dialing and each redirect hop is checked again.

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"saopanel/pkg/agentapi"
)

const (
	apiPathNetProbe = "/v1/net/probe"
	apiPathNetDNS   = "/v1/net/dns"

	codeNetTargetBlocked = "net_target_blocked"
	codePingUnavailable  = "ping_unavailable"

	netProbeBodyMaxBytes = 64 << 10
	netHostMaxLen        = 253
	netURLMaxLen         = 2048
	netDefaultTimeoutMS  = 5000
	netMinTimeoutMS      = 1000
	netMaxTimeoutMS      = 10000
)

// netProbeRequest is the strict request shape of POST /v1/net/probe. The
// timeout pointer keeps "absent" (default 5000) distinct from an explicit 0.
type netProbeRequest struct {
	Kind      string `json:"kind"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	URL       string `json:"url"`
	Method    string `json:"method"`
	TimeoutMS *int   `json:"timeout_ms"`
}

// netProbeSpec is the validated plan of one probe. It never carries a shell,
// arbitrary options or a user-supplied argv.
type netProbeSpec struct {
	kind      string
	host      string
	port      int
	rawURL    string
	method    string
	timeout   time.Duration
	timeoutMS int
}

// routeNet dispatches /v1/net. Every path under the prefix is claimed so a
// malformed child is this surface's 404, not another route's.
func (s *APIServer) routeNet(w http.ResponseWriter, r *http.Request, rid string) bool {
	switch {
	case r.URL.Path == apiPathNetProbe:
		if !requirePOST(w, r, rid) {
			return true
		}
		s.handleNetProbe(w, r, rid)
		return true
	case r.URL.Path == apiPathNetDNS:
		if requireGET(w, r, rid) {
			s.handleNetDNS(w, r, rid)
		}
		return true
	case r.URL.Path == "/v1/net" || strings.HasPrefix(r.URL.Path, "/v1/net/"):
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
		return true
	default:
		return false
	}
}

func (s *APIServer) handleNetProbe(w http.ResponseWriter, r *http.Request, rid string) {
	var req netProbeRequest
	if !decodeStrictBody(w, r, rid, netProbeBodyMaxBytes, &req) {
		return
	}
	spec, status, code, msg := validateNetProbe(req)
	if code != "" {
		writeAPIError(w, status, code, msg, rid)
		return
	}
	switch spec.kind {
	case "ping":
		s.handleNetPing(w, r, rid, spec)
	case "tcp":
		s.handleNetTCP(w, r, rid, spec)
	default:
		s.handleNetHTTP(w, r, rid, spec)
	}
}

// validateNetProbe validates the entire shape before touching the network.
// Cloud metadata literals are refused here; hostnames are checked again after
// resolution by the probe itself.
func validateNetProbe(req netProbeRequest) (netProbeSpec, int, string, string) {
	spec, msg := netProbeShape(req)
	if msg != "" {
		return spec, http.StatusUnprocessableEntity, codeArgsInvalid, msg
	}
	if netBlockedProbeTarget(spec) {
		return spec, http.StatusForbidden, codeNetTargetBlocked,
			"target is a cloud metadata address or hostname"
	}
	return spec, 0, "", ""
}

func netProbeShape(req netProbeRequest) (netProbeSpec, string) {
	spec := netProbeSpec{kind: req.Kind, host: req.Host, port: req.Port, rawURL: req.URL, method: req.Method}
	if !validNetProbeKind(spec.kind) {
		return spec, "kind must be ping, tcp or http"
	}
	timeoutMS := netDefaultTimeoutMS
	if req.TimeoutMS != nil {
		if *req.TimeoutMS < netMinTimeoutMS || *req.TimeoutMS > netMaxTimeoutMS {
			return spec, "timeout_ms must be between 1000 and 10000"
		}
		timeoutMS = *req.TimeoutMS
	}
	spec.timeoutMS = timeoutMS
	spec.timeout = time.Duration(timeoutMS) * time.Millisecond
	if err := validateProbeSpecific(&spec, req); err != "" {
		return spec, err
	}
	return spec, ""
}

func validNetProbeKind(kind string) bool {
	return kind == "ping" || kind == "tcp" || kind == "http"
}

func validateProbeSpecific(spec *netProbeSpec, req netProbeRequest) string {
	switch spec.kind {
	case "ping":
		if !validNetHost(spec.host) {
			return "host is not a valid hostname or IP address"
		}
	case "tcp":
		if !validNetHost(spec.host) {
			return "host is not a valid hostname or IP address"
		}
		if spec.port < 1 || spec.port > 65535 {
			return "port must be between 1 and 65535"
		}
	case "http":
		if _, msg := parseHTTPProbeURL(req.URL); msg != "" {
			return msg
		}
		method := strings.ToUpper(req.Method)
		if method == "" {
			method = http.MethodGet
		}
		if method != http.MethodGet && method != http.MethodHead {
			return "method must be GET or HEAD"
		}
		spec.method = method
	}
	if req.Port != 0 && (req.Port < 1 || req.Port > 65535) {
		return "port must be between 1 and 65535"
	}
	return ""
}

func parseHTTPProbeURL(raw string) (*url.URL, string) {
	if raw == "" {
		return nil, "url is required for kind=http"
	}
	if len(raw) > netURLMaxLen {
		return nil, "url is longer than 2048 bytes"
	}
	if strings.ContainsAny(raw, "\x00\r\n\t ") {
		return nil, "url contains whitespace or control characters"
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, "url is not a valid absolute URL"
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, "url scheme must be http or https"
	}
	if !validNetHost(u.Hostname()) {
		return nil, "url host is not a valid hostname or IP address"
	}
	return u, ""
}

// netBlockedProbeTarget checks literals and blocked metadata hostnames. Named
// hosts are also resolved and checked by the probes before connecting.
func netBlockedProbeTarget(spec netProbeSpec) bool {
	if spec.kind == "http" {
		u, err := url.Parse(spec.rawURL)
		if err != nil {
			return false
		}
		return netBlockedHostLiteral(u.Hostname())
	}
	return netBlockedHostLiteral(spec.host)
}

// validNetHost accepts hostname and IPv4/IPv6 characters only. A leading '-'
// is refused so a value can never be read as an option by an argv tool.
func validNetHost(host string) bool {
	if host == "" || len(host) > netHostMaxLen || host[0] == '-' {
		return false
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.', c == '-', c == '_', c == ':':
		default:
			return false
		}
	}
	return true
}

// envelopeData wraps one successful data result in the shared envelope.
func envelopeData(data any, rid string) agentapi.Envelope {
	return agentapi.Envelope{OK: true, Data: data, RequestID: rid}
}
