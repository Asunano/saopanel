package agentcore

// The three probe kinds. Each one validates its target again after DNS
// resolution and treats network failures as diagnostic data (HTTP 200 with an
// error field), while a metadata target is always a 403 net_target_blocked.

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"
)

const (
	netPingTimeout   = 10 * time.Second
	netPingMaxOutput = 4 << 10
	netHTTPMaxBody   = 2 << 10
	netHTTPMaxRedirs = 3
)

// NetPingResult is the data of POST /v1/net/probe kind=ping.
type NetPingResult struct {
	Kind      string `json:"kind"`
	Host      string `json:"host"`
	OK        bool   `json:"ok"`
	Output    string `json:"output"`
	Truncated bool   `json:"truncated"`
	Error     string `json:"error,omitempty"`
	ElapsedMS int64  `json:"elapsed_ms"`
}

// NetTCPResult is the data of POST /v1/net/probe kind=tcp.
type NetTCPResult struct {
	Kind      string `json:"kind"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Connected bool   `json:"connected"`
	Error     string `json:"error,omitempty"`
	ElapsedMS int64  `json:"elapsed_ms"`
}

// NetHTTPResult is the data of POST /v1/net/probe kind=http.
type NetHTTPResult struct {
	Kind        string `json:"kind"`
	URL         string `json:"url"`
	FinalURL    string `json:"final_url"`
	Status      int    `json:"status"`
	Bytes       int    `json:"bytes"`
	ContentType string `json:"content_type"`
	Server      string `json:"server,omitempty"`
	Location    string `json:"location,omitempty"`
	BodyExcerpt string `json:"body_excerpt,omitempty"`
	Error       string `json:"error,omitempty"`
	ElapsedMS   int64  `json:"elapsed_ms"`
}

func (s *APIServer) handleNetPing(w http.ResponseWriter, r *http.Request, rid string, spec netProbeSpec) {
	ctx, cancel := context.WithTimeout(r.Context(), netPingTimeout)
	defer cancel()
	started := time.Now()
	res := NetPingResult{Kind: "ping", Host: spec.host}
	ip, err := resolvePingIP(ctx, spec.host)
	if err != nil {
		if errors.Is(err, errNetTargetBlocked) {
			writeAPIError(w, http.StatusForbidden, codeNetTargetBlocked,
				"target resolves to a cloud metadata address", rid)
			return
		}
		res.Error = err.Error()
		res.ElapsedMS = time.Since(started).Milliseconds()
		s.finishNetPing(w, r, rid, spec, res)
		return
	}
	bin, ok := findFixedBinary("/bin/ping", "/usr/bin/ping")
	if !ok {
		writeAPIError(w, http.StatusServiceUnavailable, codePingUnavailable,
			"the ping binary is not installed on this node", rid)
		return
	}
	out := runFixedArgv(ctx, pingArgv(bin, ip), netPingMaxOutput, netPingMaxOutput)
	res.ElapsedMS = time.Since(started).Milliseconds()
	res.Output, _, res.Truncated = clampCombinedOutput(out.stdout, out.stderr,
		out.stdoutTrunc, out.stderrTrunc, netPingMaxOutput)
	res.OK = out.exitCode == 0 && !out.timedOut && !out.startErr
	applyPingError(&res, out)
	s.finishNetPing(w, r, rid, spec, res)
}

func resolvePingIP(ctx context.Context, host string) (net.IP, error) {
	ips, err := resolveAllowedNetIPs(ctx, host)
	if err != nil {
		return nil, err
	}
	for _, ip := range ips {
		if ip.To4() != nil {
			return ip, nil
		}
	}
	return ips[0], nil
}

func pingArgv(bin string, ip net.IP) []string {
	argv := []string{bin, "-n", "-c", "3", "-W", "2"}
	if ip.To4() == nil {
		argv = append(argv, "-6")
	}
	return append(argv, ip.String())
}

func applyPingError(res *NetPingResult, out fixedExecResult) {
	switch {
	case out.timedOut:
		res.OK = false
		res.Error = "ping timed out"
	case out.startErr && out.err != nil:
		res.OK = false
		res.Error = out.err.Error()
	}
}

func (s *APIServer) finishNetPing(w http.ResponseWriter, r *http.Request, rid string,
	spec netProbeSpec, res NetPingResult) {
	s.emitActionAudit(r, "net.probe", "net.ping", spec.host,
		map[string]any{"kind": "ping", "ok": res.OK, "elapsed_ms": res.ElapsedMS})
	writeAPIJSON(w, http.StatusOK, envelopeData(res, rid))
}

func (s *APIServer) handleNetTCP(w http.ResponseWriter, r *http.Request, rid string, spec netProbeSpec) {
	ctx, cancel := context.WithTimeout(r.Context(), netMaxTimeoutMS*time.Millisecond)
	defer cancel()
	started := time.Now()
	res := NetTCPResult{Kind: "tcp", Host: spec.host, Port: spec.port}
	ips, err := resolveAllowedNetIPs(ctx, spec.host)
	if err != nil {
		if errors.Is(err, errNetTargetBlocked) {
			writeAPIError(w, http.StatusForbidden, codeNetTargetBlocked,
				"target resolves to a cloud metadata address", rid)
			return
		}
		res.Error = err.Error()
		res.ElapsedMS = time.Since(started).Milliseconds()
		s.finishNetTCP(w, r, rid, res)
		return
	}
	conn, err := dialAllowedTCP(ips, spec.port, spec.timeout)
	if err != nil {
		res.Error = err.Error()
	} else {
		res.Connected = true
		_ = conn.Close()
	}
	res.ElapsedMS = time.Since(started).Milliseconds()
	s.finishNetTCP(w, r, rid, res)
}

func dialAllowedTCP(ips []net.IP, port int, timeout time.Duration) (net.Conn, error) {
	var lastErr error
	for _, ip := range ips {
		addr := net.JoinHostPort(ip.String(), strconv.Itoa(port))
		conn, err := net.DialTimeout("tcp", addr, timeout)
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		return nil, errNetNoAddress
	}
	return nil, lastErr
}

func (s *APIServer) finishNetTCP(w http.ResponseWriter, r *http.Request, rid string, res NetTCPResult) {
	s.emitActionAudit(r, "net.probe", "net.tcp_check", net.JoinHostPort(res.Host, strconv.Itoa(res.Port)),
		map[string]any{"kind": "tcp", "connected": res.Connected, "elapsed_ms": res.ElapsedMS})
	writeAPIJSON(w, http.StatusOK, envelopeData(res, rid))
}

func (s *APIServer) handleNetHTTP(w http.ResponseWriter, r *http.Request, rid string, spec netProbeSpec) {
	ctx, cancel := context.WithTimeout(r.Context(), spec.timeout)
	defer cancel()
	started := time.Now()
	res := NetHTTPResult{Kind: "http", URL: spec.rawURL, FinalURL: spec.rawURL}
	req, err := http.NewRequestWithContext(ctx, spec.method, spec.rawURL, nil)
	if err != nil {
		res.Error = err.Error()
		res.ElapsedMS = time.Since(started).Milliseconds()
		s.finishNetHTTP(w, r, rid, spec, res)
		return
	}
	client := newNetHTTPClient(ctx, spec.timeout)
	resp, err := client.Do(req)
	if err != nil {
		res.ElapsedMS = time.Since(started).Milliseconds()
		if errors.Is(err, errNetTargetBlocked) {
			writeAPIError(w, http.StatusForbidden, codeNetTargetBlocked,
				"target or redirect resolves to a cloud metadata address", rid)
			return
		}
		res.Error = err.Error()
		s.finishNetHTTP(w, r, rid, spec, res)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, netHTTPMaxBody))
	fillHTTPResult(&res, resp, body)
	if readErr != nil {
		res.Error = readErr.Error()
	}
	res.ElapsedMS = time.Since(started).Milliseconds()
	s.finishNetHTTP(w, r, rid, spec, res)
}

func fillHTTPResult(res *NetHTTPResult, resp *http.Response, body []byte) {
	res.Status = resp.StatusCode
	res.Bytes = len(body)
	res.ContentType = resp.Header.Get("Content-Type")
	res.Server = resp.Header.Get("Server")
	res.Location = resp.Header.Get("Location")
	if resp.Request != nil && resp.Request.URL != nil {
		res.FinalURL = resp.Request.URL.String()
	} else {
		res.FinalURL = res.URL
	}
	res.BodyExcerpt = netBodyExcerpt(body)
}

func newNetHTTPClient(ctx context.Context, timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: timeout}
	transport := &http.Transport{
		Proxy:                 nil,
		DisableKeepAlives:     true,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		DialContext: func(dctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := resolveAllowedNetIPs(dctx, host)
			if err != nil {
				return nil, err
			}
			return dialAllowedHTTP(dialer, dctx, network, ips, port)
		},
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > netHTTPMaxRedirs {
				return errors.New("stopped after 3 redirects")
			}
			return checkNetURLTarget(ctx, req.URL)
		},
	}
}

func dialAllowedHTTP(dialer *net.Dialer, ctx context.Context, network string,
	ips []net.IP, port string) (net.Conn, error) {
	var lastErr error
	for _, ip := range ips {
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		return nil, errNetNoAddress
	}
	return nil, lastErr
}

func (s *APIServer) finishNetHTTP(w http.ResponseWriter, r *http.Request, rid string,
	spec netProbeSpec, res NetHTTPResult) {
	s.emitActionAudit(r, "net.probe", "net.http_probe", spec.rawURL,
		map[string]any{"kind": "http", "status": res.Status, "elapsed_ms": res.ElapsedMS})
	writeAPIJSON(w, http.StatusOK, envelopeData(res, rid))
}

// netBodyExcerpt keeps printable UTF-8 text and writes a placeholder for
// binary bodies. If the 2 KiB read cut a trailing multi-byte rune it trims
// that incomplete tail instead of reporting the body as binary.
func netBodyExcerpt(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	text := raw
	if !utf8.Valid(text) {
		trimmed := trimIncompleteUTF8(text)
		if trimmed == nil {
			return binaryExcerpt(len(raw))
		}
		text = trimmed
	}
	if !netPrintableText(text) {
		return binaryExcerpt(len(raw))
	}
	return string(text)
}

func trimIncompleteUTF8(raw []byte) []byte {
	for cut := 1; cut < utf8.UTFMax && cut <= len(raw); cut++ {
		prefix := raw[:len(raw)-cut]
		tail := raw[len(raw)-cut:]
		if utf8.Valid(prefix) && incompleteRunePrefix(tail) {
			return prefix
		}
	}
	return nil
}

func incompleteRunePrefix(tail []byte) bool {
	if len(tail) == 0 {
		return false
	}
	expected := 0
	switch b := tail[0]; {
	case b&0xE0 == 0xC0:
		expected = 2
	case b&0xF0 == 0xE0:
		expected = 3
	case b&0xF8 == 0xF0:
		expected = 4
	default:
		return false
	}
	if len(tail) >= expected {
		return false
	}
	for _, c := range tail[1:] {
		if c&0xC0 != 0x80 {
			return false
		}
	}
	return true
}

func netPrintableText(raw []byte) bool {
	for _, r := range string(raw) {
		if r == '\n' || r == '\r' || r == '\t' {
			continue
		}
		if r == 0 || r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return false
		}
	}
	return true
}

func binaryExcerpt(n int) string {
	return "[binary content omitted: " + strconv.Itoa(n) + " bytes]"
}
