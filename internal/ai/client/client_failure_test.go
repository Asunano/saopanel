package client

// The failure half of the client contract: what a classified error means, what
// it must never echo, and which failures are worth a retry.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestStatusClassification covers the acceptance table: 401 no retry, 429 with
// retry_after, 5xx treated as unreachable (retry once).
func TestStatusClassification(t *testing.T) {
	cases := []struct {
		status     int
		header     string
		wantCode   string
		wantRetry  bool
		wantAfter  time.Duration
		stopBefore bool
	}{
		{status: 401, wantCode: CodeUnauthorized},
		{status: 403, wantCode: CodeUnauthorized},
		{status: 429, header: "3", wantCode: CodeRateLimited, wantAfter: 3 * time.Second},
		{status: 500, wantCode: CodeUnreachable, wantRetry: true},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if tc.header != "" {
				w.Header().Set("Retry-After", tc.header)
			}
			w.WriteHeader(tc.status)
			fmt.Fprint(w, `{"error":{"message":"nope"}}`)
		}))
		_, err := New().Stream(context.Background(), testReq(srv.URL), Callbacks{})
		srv.Close()

		var ce *Error
		if !errors.As(err, &ce) {
			t.Fatalf("status %d: err = %v, want a classified Error", tc.status, err)
		}
		if ce.Code != tc.wantCode || ce.Retryable != tc.wantRetry {
			t.Fatalf("status %d: %+v", tc.status, ce)
		}
		if ce.RetryAfter != tc.wantAfter {
			t.Fatalf("status %d: retry_after = %v, want %v", tc.status, ce.RetryAfter, tc.wantAfter)
		}
	}
}

// TestUpstreamEchoedKeyIsNotInError: a gateway that quotes Authorization in
// its error body must not put that body into the classified message.
func TestUpstreamEchoedKeyIsNotInError(t *testing.T) {
	const key = "sk-live-echoed-ABCDEF1234"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprintf(w, `{"error":{"message":"invalid token %s"}}`, r.Header.Get("Authorization"))
	}))
	defer srv.Close()

	req := testReq(srv.URL)
	req.APIKey = key
	_, err := New().Stream(context.Background(), req, Callbacks{})
	var ce *Error
	if !errors.As(err, &ce) || ce.Code != CodeUnauthorized {
		t.Fatalf("err = %v, want provider_unauthorized", err)
	}
	if strings.Contains(ce.Msg, key) || strings.Contains(ce.Msg, "sk-live") ||
		strings.Contains(err.Error(), key) {
		t.Fatalf("the echoed key survived into the error: msg=%q err=%q", ce.Msg, err)
	}
}

// TestUnreachableIsRetryable: a closed port is the "provider_unreachable" case.
func TestUnreachableIsRetryable(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := l.Addr().String()
	l.Close() // nothing listening now

	_, err = New().Stream(context.Background(), testReq("http://"+addr), Callbacks{})
	var ce *Error
	if !errors.As(err, &ce) || ce.Code != CodeUnreachable || !ce.Retryable {
		t.Fatalf("err = %v, want provider_unreachable/retryable", err)
	}
}

// TestTimeoutIsClassifiedAndRetryable: a server that never answers.
func TestTimeoutIsClassifiedAndRetryable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		// Keep writing so the server notices the client going away; a handler
		// that only sleeps hides the disconnect and makes Close() hang.
		deadline := time.After(3 * time.Second)
		for {
			select {
			case <-r.Context().Done():
				return
			case <-deadline:
				return
			default:
			}
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			time.Sleep(20 * time.Millisecond)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_, err := New().Stream(ctx, testReq(srv.URL), Callbacks{})
	var ce *Error
	if !errors.As(err, &ce) || ce.Code != CodeTimeout || !ce.Retryable {
		t.Fatalf("err = %v, want provider_timeout/retryable", err)
	}
}

// TestCancelStopsTheUpstream is the Ctrl-C acceptance item: the request context
// reaches net/http, the handler sees its context die, and the call returns
// immediately instead of waiting for the 60s client timeout.
func TestCancelStopsTheUpstream(t *testing.T) {
	upstreamDone := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		// A write is how a server learns the client is gone: the first failed
		// flush after the cancel is the proof the upstream request died.
		deadline := time.After(5 * time.Second)
		for {
			select {
			case <-r.Context().Done():
				close(upstreamDone)
				return
			case <-deadline:
				return
			default:
			}
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				close(upstreamDone)
				return
			}
			w.(http.Flusher).Flush()
			time.Sleep(20 * time.Millisecond)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	_, err := New().Stream(ctx, testReq(srv.URL), Callbacks{})
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Stream took %v after cancel, want < 1s", elapsed)
	}
	if !errors.Is(err, context.Canceled) && err == nil {
		t.Fatalf("err = %v, want the cancellation to surface", err)
	}
	select {
	case <-upstreamDone:
	case <-time.After(time.Second):
		t.Fatal("upstream request was not cancelled within 1s")
	}
}

// TestNoKeyMeansNoAuthorizationHeader: ollama takes none, and sending an empty
// bearer token upsets some gateways.
func TestNoKeyMeansNoAuthorizationHeader(t *testing.T) {
	var seen string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	req := testReq(srv.URL)
	req.APIKey = ""
	if _, err := New().Stream(context.Background(), req, Callbacks{}); err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if seen != "" {
		t.Fatalf("Authorization = %q, want none", seen)
	}
}

// TestBadFrameIsReported: a proxy that injects HTML must not parse as silence.
func TestBadFrameIsReported(t *testing.T) {
	srv := newSSE(t, `<html>gateway</html>`)
	_, err := New().Stream(context.Background(), testReq(srv.URL), Callbacks{})
	var ce *Error
	if !errors.As(err, &ce) || ce.Code != CodeBadResponse {
		t.Fatalf("err = %v, want provider_bad_response", err)
	}
}

func TestRedactSinglePassTerminates(t *testing.T) {
	cases := []struct{ in, want string }{
		{"bad token sk-", "bad token sk-***"},
		{"sk-***", "sk-***"},
		{"note sk-.", "note sk-***."},
		{"sk-live-ABCDEF1234", "sk-***"},
		{"sk-live-ABCDEF1234 and sk-other_99", "sk-*** and sk-***"},
	}
	for _, tc := range cases {
		if got := redact(tc.in); got != tc.want {
			t.Fatalf("redact(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if got := redact("sk-***"); got != "sk-***" {
		t.Fatalf("redact is not idempotent: %q", got)
	}
}

func TestHTTP200WithoutSSEFrameIsBadResponse(t *testing.T) {
	cases := []struct{ name, contentType, body string }{
		{"json", "application/json", `{"choices":[{"message":{"content":"hello"}}]}`},
		{"html", "text/html", `<html><body>gateway error</body></html>`},
		{"empty", "text/event-stream", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(srv.Close)
			c := &Client{HTTP: srv.Client()}
			res, err := c.Stream(context.Background(), Request{
				BaseURL: srv.URL + "/v1", Model: "m",
			}, Callbacks{})
			if err == nil {
				t.Fatalf("non-SSE 200 became success: %+v", res)
			}
			var ce *Error
			if !errors.As(err, &ce) || ce.Code != CodeBadResponse {
				t.Fatalf("error = %v, want %s", err, CodeBadResponse)
			}
		})
	}
}

func TestAssistantToolCallsUsesWireName(t *testing.T) {
	calls := []ToolCall{{
		ID: "call_1", Name: "site.list", WireName: "site_list",
		Args: json.RawMessage(`{}`),
	}}
	got := AssistantToolCalls(calls)
	if len(got) != 1 || got[0].Function.Name != "site_list" {
		t.Fatalf("assistant tool name = %+v, want site_list", got)
	}
}
