package bff

// The transport seam: New must install the loopback transport, a replaced
// transport must receive the same ProxyRequest a caller built, and loopback
// address validation must survive the split. Behaviour of the loopback path
// itself is pinned by the agentclient_* tests.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// loopbackOf returns the transport New installed, so a test can drive its
// http.Client (a probe RoundTripper) the way it used to reach Client.http.
func loopbackOf(t *testing.T, c *Client) *LoopbackTransport {
	t.Helper()
	lt, ok := c.transport.(*LoopbackTransport)
	if !ok {
		t.Fatalf("default transport = %T, want *LoopbackTransport", c.transport)
	}
	return lt
}

// fakeTransport is the injectable double: it records what it was handed and
// answers with a canned response, so a test can prove the client delegates
// rather than calling the agent itself.
type fakeTransport struct {
	nodeID, addr string
	req          ProxyRequest

	streamNode, streamAddr string
	streamReq              ProxyRequest

	resp       Response
	err        error
	streamResp *http.Response

	// calls counts Do/Stream entries, so a guard test can prove a refused
	// write never reached the inner transport.
	calls int
}

func (f *fakeTransport) Do(_ context.Context, nodeID, addr string, req ProxyRequest) (Response, error) {
	f.calls++
	f.nodeID, f.addr, f.req = nodeID, addr, req
	return f.resp, f.err
}

func (f *fakeTransport) Stream(_ context.Context, nodeID, addr string, req ProxyRequest) (*http.Response, error) {
	f.calls++
	f.streamNode, f.streamAddr, f.streamReq = nodeID, addr, req
	return f.streamResp, f.err
}

func TestNewInstallsLoopbackTransport(t *testing.T) {
	c := New(writeToken(t, "token-default", 0o600), testLogger())
	lt := loopbackOf(t, c)
	if lt.creds != c.creds {
		t.Fatal("transport does not share the client's credentials: SetSigner/SetReadOnly would be lost")
	}
}

// TestClientDelegatesDoToTransport proves the client no longer performs the
// call itself: an absent token file would fail a real loopback Do, and every
// ProxyRequest field reaches the transport unchanged.
func TestClientDelegatesDoToTransport(t *testing.T) {
	// The token file is absent on purpose: a client that still read it would
	// answer ErrAgentAPIUnavailable instead of the canned response.
	c := New(filepath.Join(t.TempDir(), "absent.token"), testLogger())
	fake := &fakeTransport{resp: Response{
		Status: http.StatusOK, Body: []byte(`{"ok":true}`), ETag: `"site:1"`,
		ContentType: "application/json", RetryAfter: "7",
	}}
	c.installTransport(fake)

	h := http.Header{}
	h.Set("If-None-Match", `"site:1"`)
	approval := &ApprovalRequest{NodeID: "n1", Tool: ApprovalToolSitesUpdate, Actor: "alice"}
	want := ProxyRequest{
		Method: http.MethodPut, NodeID: "n1", Path: "/v1/sites/s1", RawQuery: "dry_run=1",
		Header: h, BodyBytes: []byte(`{"root":"/srv/s1"}`), Timeout: 42 * time.Second,
		Approval: approval,
	}
	ctx := WithRequestID(context.Background(), "req-transport-1")
	resp, err := c.Do(ctx, "http://127.0.0.1:7443", want)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}

	if fake.nodeID != "n1" || fake.addr != "http://127.0.0.1:7443" {
		t.Fatalf("transport saw node %q addr %q", fake.nodeID, fake.addr)
	}
	got := fake.req
	if got.Method != want.Method || got.NodeID != want.NodeID || got.Path != want.Path ||
		got.RawQuery != want.RawQuery || got.Timeout != want.Timeout {
		t.Fatalf("transport request = %+v, want method/path/query/timeout from %+v", got, want)
	}
	if got.Header.Get("If-None-Match") != `"site:1"` {
		t.Fatalf("header = %q, want the caller's If-None-Match", got.Header)
	}
	if !bytes.Equal(got.BodyBytes, want.BodyBytes) {
		t.Fatalf("body bytes = %q, want %q", got.BodyBytes, want.BodyBytes)
	}
	if got.Body != nil {
		t.Fatal("transport received a Body reader the caller did not set")
	}
	if got.Approval != approval {
		t.Fatalf("approval = %+v, want the caller's request", got.Approval)
	}
	if resp.Status != http.StatusOK || string(resp.Body) != `{"ok":true}` || resp.RetryAfter != "7" {
		t.Fatalf("response = %+v, want the transport's answer verbatim", resp)
	}
}

func TestClientDelegatesStreamToTransport(t *testing.T) {
	c := New(filepath.Join(t.TempDir(), "absent.token"), testLogger())
	body := io.NopCloser(strings.NewReader("id: 1\ndata: {}\n\n"))
	fake := &fakeTransport{streamResp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       body,
	}}
	c.installTransport(fake)

	resp, err := c.Stream(context.Background(), "http://127.0.0.1:7443", ProxyRequest{
		Method: http.MethodGet, NodeID: "n2", Path: "/v1/logs/tail/stream", RawQuery: "site=s1",
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if fake.streamNode != "n2" || fake.streamAddr != "http://127.0.0.1:7443" {
		t.Fatalf("transport saw node %q addr %q", fake.streamNode, fake.streamAddr)
	}
	if fake.streamReq.Path != "/v1/logs/tail/stream" || fake.streamReq.RawQuery != "site=s1" {
		t.Fatalf("transport request = %+v", fake.streamReq)
	}
	if resp != fake.streamResp {
		t.Fatal("Stream dropped the transport's response")
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil || string(data) != "id: 1\ndata: {}\n\n" {
		t.Fatalf("body = %q, %v", data, err)
	}
	_ = resp.Body.Close()
}

// TestLoopbackTransportRejectsNonLoopbackTargets keeps the one-address rule at
// the transport that owns it: a remote or TLS address is refused before any
// credential is read, for Do and Stream alike.
func TestLoopbackTransportRejectsNonLoopbackTargets(t *testing.T) {
	lt := newLoopbackTransport(newCredentials(writeToken(t, "token-loopback", 0o600)), testLogger())
	for _, addr := range []string{
		"",
		"https://127.0.0.1:7443",
		"http://example.com:7443",
		"http://10.1.2.3:7443",
		"http://127.0.0.1:7443/v1",
		"http://user:pass@127.0.0.1:7443",
	} {
		pr := ProxyRequest{Method: http.MethodGet, NodeID: "n1", Path: "/v1/files/roots"}
		if _, err := lt.Do(context.Background(), "n1", addr, pr); !errors.Is(err, ErrAgentAPIUnavailable) {
			t.Fatalf("Do(%q) err = %v, want ErrAgentAPIUnavailable", addr, err)
		}
		if _, err := lt.Stream(context.Background(), "n1", addr, pr); !errors.Is(err, ErrAgentAPIUnavailable) {
			t.Fatalf("Stream(%q) err = %v, want ErrAgentAPIUnavailable", addr, err)
		}
	}
}
