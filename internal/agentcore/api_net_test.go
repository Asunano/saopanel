package agentcore

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func netProbeCall(t *testing.T, s *APIServer, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw := jsonBytes(t, body)
	return apiWriteBody(t, s, http.MethodPost, apiPathNetProbe, apiTestToken, raw, nil)
}

func reserveClosedLoopbackPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve loopback port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	return port
}

func metadataProbeCases() []map[string]any {
	metadataURL := "http://169.254.169.254/latest/meta-data/"
	return []map[string]any{
		{"kind": "http", "url": metadataURL},
		{"kind": "tcp", "host": "169.254.169.254", "port": 80},
		{"kind": "tcp", "host": "169.254.170.2", "port": 80},
		{"kind": "tcp", "host": "100.100.100.200", "port": 80},
		{"kind": "tcp", "host": "fd00:ec2::254", "port": 80},
		{"kind": "tcp", "host": "fe80::a9fe:a9fe", "port": 80},
		{"kind": "ping", "host": "metadata.google.internal"},
		{"kind": "ping", "host": "metadata.goog"},
		{"kind": "ping", "host": "instance-data"},
	}
}

func TestAPINetProbeBlocksMetadata(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	for _, body := range metadataProbeCases() {
		rec := netProbeCall(t, s, body)
		wantAPIError(t, rec, http.StatusForbidden, codeNetTargetBlocked)
	}
}

func invalidProbeBodies() []map[string]any {
	return []map[string]any{
		{"kind": "bogus", "host": "127.0.0.1"},
		{"kind": "ping", "host": "-rf"},
		{"kind": "ping", "host": "127.0.0.1/x"},
		{"kind": "ping", "host": "127.0.0.1 x"},
		{"kind": "ping", "host": strings.Repeat("a", netHostMaxLen+1)},
		{"kind": "tcp", "host": "127.0.0.1", "port": 0},
		{"kind": "tcp", "host": "127.0.0.1", "port": 70000},
		{"kind": "tcp", "host": "127.0.0.1", "port": 80, "port_extra": 1},
		{"kind": "http", "url": "ftp://127.0.0.1/"},
		{"kind": "http", "url": "http://127.0.0.1/" + strings.Repeat("a", netURLMaxLen)},
		{"kind": "http", "url": "http://127.0.0.1/", "method": "POST"},
		{"kind": "http", "url": "http://127.0.0.1/", "method": "HEAD", "timeout_ms": 999},
		{"kind": "ping", "host": "127.0.0.1", "timeout_ms": 10001},
		{"kind": "ping", "host": "127.0.0.1", "extra": true},
	}
}

func TestAPINetProbeValidation(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	for _, body := range invalidProbeBodies() {
		rec := netProbeCall(t, s, body)
		wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
	}
}

func TestAPINetProbePingLoopback(t *testing.T) {
	if _, ok := findFixedBinary("/bin/ping", "/usr/bin/ping"); !ok {
		t.Skip("ping binary is not installed")
	}
	s, _ := newTestAPIServer(t, APIOptions{})
	rec := netProbeCall(t, s, map[string]any{"kind": "ping", "host": "127.0.0.1", "timeout_ms": 2000})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	res := dataAs[NetPingResult](t, envelopeOf(t, rec))
	if res.Kind != "ping" || res.Host != "127.0.0.1" || !res.OK || res.ElapsedMS < 0 {
		t.Fatalf("ping result = %+v", res)
	}
	if res.Output == "" {
		t.Fatalf("ping output is empty: %+v", res)
	}
}

func TestAPINetProbeTCP(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	rec := netProbeCall(t, s, map[string]any{"kind": "tcp", "host": "127.0.0.1", "port": port})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	res := dataAs[NetTCPResult](t, envelopeOf(t, rec))
	if res.Kind != "tcp" || res.Host != "127.0.0.1" || res.Port != port || !res.Connected || res.Error != "" {
		t.Fatalf("tcp result = %+v", res)
	}
	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	rec = netProbeCall(t, s, map[string]any{"kind": "tcp", "host": "127.0.0.1", "port": port})
	res = dataAs[NetTCPResult](t, envelopeOf(t, rec))
	if rec.Code != http.StatusOK || res.Connected || res.Error == "" {
		t.Fatalf("closed tcp result = code %d, %+v", rec.Code, res)
	}
}

func TestAPINetProbeHTTPServer(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Server", "probe-test")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(strings.Repeat("a", 4096)))
	}))
	defer srv.Close()
	target := srv.URL + "/hello"
	rec := netProbeCall(t, s, map[string]any{"kind": "http", "url": target})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	res := dataAs[NetHTTPResult](t, envelopeOf(t, rec))
	if res.Kind != "http" || res.URL != target || res.FinalURL != target || res.Status != http.StatusCreated {
		t.Fatalf("http result = %+v", res)
	}
	if res.Bytes != netHTTPMaxBody || len(res.BodyExcerpt) != netHTTPMaxBody {
		t.Fatalf("body not capped: bytes=%d excerpt=%d", res.Bytes, len(res.BodyExcerpt))
	}
	if !strings.Contains(res.ContentType, "text/plain") || res.Server != "probe-test" || res.Error != "" {
		t.Fatalf("http metadata = %+v", res)
	}
}

func TestAPINetProbeHTTPBinaryBody(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte{0x00, 0x01, 0x02, 0xff})
	}))
	defer srv.Close()
	rec := netProbeCall(t, s, map[string]any{"kind": "http", "url": srv.URL})
	res := dataAs[NetHTTPResult](t, envelopeOf(t, rec))
	if rec.Code != http.StatusOK || !strings.Contains(res.BodyExcerpt, "binary") {
		t.Fatalf("binary body = code %d, %+v", rec.Code, res)
	}
}

func TestAPINetProbeHTTPRedirectToMetadata(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer srv.Close()
	rec := netProbeCall(t, s, map[string]any{"kind": "http", "url": srv.URL})
	wantAPIError(t, rec, http.StatusForbidden, codeNetTargetBlocked)
}

func TestAPINetProbeHTTPConnectionFailure(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	port := reserveClosedLoopbackPort(t)
	target := "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	rec := netProbeCall(t, s, map[string]any{"kind": "http", "url": target})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	res := dataAs[NetHTTPResult](t, envelopeOf(t, rec))
	if res.Status != 0 || res.Error == "" {
		t.Fatalf("connection failure = %+v", res)
	}
}

func TestAPINetDNSLocalhost(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	rec := apiGet(t, s, apiPathNetDNS+"?name=localhost&type=A", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	res := dataAs[NetDNSResult](t, envelopeOf(t, rec))
	if res.Name != "localhost" || res.Type != "A" || res.Error != "" || res.ElapsedMS < 0 {
		t.Fatalf("dns result = %+v", res)
	}
	found := false
	for _, record := range res.Records {
		if record == "127.0.0.1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("A records = %v, want 127.0.0.1", res.Records)
	}
}

func TestAPINetDNSDefaultTypeAndErrors(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	rec := apiGet(t, s, apiPathNetDNS+"?name=localhost", nil)
	res := dataAs[NetDNSResult](t, envelopeOf(t, rec))
	if rec.Code != http.StatusOK || res.Type != "A" || res.Error != "" {
		t.Fatalf("default type result = code %d, %+v", rec.Code, res)
	}
	bad := url.Values{"name": {"localhost"}, "type": {"SRV"}}.Encode()
	wantAPIError(t, apiGet(t, s, apiPathNetDNS+"?"+bad, nil),
		http.StatusUnprocessableEntity, codeArgsInvalid)
	wantAPIError(t, apiGet(t, s, apiPathNetDNS, nil),
		http.StatusUnprocessableEntity, codeArgsInvalid)
	wantAPIError(t, apiGet(t, s, apiPathNetDNS+"?name="+url.QueryEscape("bad name"), nil),
		http.StatusUnprocessableEntity, codeArgsInvalid)
}

func TestAPINetDNSLookupFailureIsData(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	rec := apiGet(t, s, apiPathNetDNS+"?name=does-not-exist.invalid&type=A", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	res := dataAs[NetDNSResult](t, envelopeOf(t, rec))
	if res.Error == "" || res.Records == nil {
		t.Fatalf("dns failure result = %+v", res)
	}
}

func TestAPINetMethodsAndUnknownPaths(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	rec := apiDo(t, s, http.MethodGet, apiPathNetProbe, apiTestToken, "")
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("GET probe = %d Allow %q (%s)", rec.Code, rec.Header().Get("Allow"), rec.Body)
	}
	rec = apiWriteBody(t, s, http.MethodPost, apiPathNetDNS, apiTestToken, nil, nil)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("POST dns = %d Allow %q (%s)", rec.Code, rec.Header().Get("Allow"), rec.Body)
	}
	rec = apiDo(t, s, http.MethodGet, "/v1/net/unknown", apiTestToken, "")
	wantAPIError(t, rec, http.StatusNotFound, "not_found")
}
