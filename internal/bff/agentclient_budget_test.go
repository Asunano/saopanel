package bff

// This file is the per-call budget: the client carries none, Do applies
// ProxyRequest.Timeout, and the caller's own deadline can only shorten it. It
// is separate because agentclient_test.go sits at the architecture file budget.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// budgetProbe replaces the transport to read the deadline Do put on the
// outbound request. It answers at once, so the assertion costs no sleep.
type budgetProbe struct {
	has       bool
	remaining time.Duration
}

func (p *budgetProbe) RoundTrip(r *http.Request) (*http.Response, error) {
	deadline, ok := r.Context().Deadline()
	p.has, p.remaining = ok, 0
	if ok {
		p.remaining = time.Until(deadline)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"ok":true,"data":{}}`)),
		Request:    r,
	}, nil
}

// TestDoDefaultBudgetIsFiveSeconds pins the two halves of the fix: the client
// carries no budget of its own, and a call that names none still gets the 5s
// default as a per-request deadline.
func TestDoDefaultBudgetIsFiveSeconds(t *testing.T) {
	c := New(writeToken(t, "token-budget-default", 0o600), testLogger())
	lt := loopbackOf(t, c)
	if lt.http.Timeout != 0 {
		t.Fatalf("client timeout = %s, want none: the budget is per call", lt.http.Timeout)
	}
	probe := &budgetProbe{}
	lt.http.Transport = probe

	if _, err := c.Do(context.Background(), "http://127.0.0.1:7443",
		ProxyRequest{Path: "/v1/files/roots"}); err != nil {
		t.Fatalf("Do: %v", err)
	}
	if !probe.has {
		t.Fatal("request carried no deadline: the 5s default was not applied")
	}
	if probe.remaining <= DefaultTimeout-time.Second || probe.remaining > DefaultTimeout {
		t.Fatalf("budget = %s, want ~%s", probe.remaining, DefaultTimeout)
	}
}

// TestDoExplicitBudgetOverridesDefault is the long-action case: one call asks
// for 15 min while every other call keeps the 5s default.
func TestDoExplicitBudgetOverridesDefault(t *testing.T) {
	const budget = 15 * time.Minute
	c := New(writeToken(t, "token-budget-explicit", 0o600), testLogger())
	probe := &budgetProbe{}
	loopbackOf(t, c).http.Transport = probe

	if _, err := c.Do(context.Background(), "http://127.0.0.1:7443",
		ProxyRequest{Method: http.MethodPost, Path: "/v1/images/pull", Timeout: budget}); err != nil {
		t.Fatalf("Do: %v", err)
	}
	if !probe.has || probe.remaining <= budget-2*time.Second || probe.remaining > budget {
		t.Fatalf("budget = %s (set %v), want ~%s", probe.remaining, probe.has, budget)
	}
}

// TestDoNearerCallerDeadlineWins keeps the long agent budget from outliving the
// browser request behind it: the shorter deadline stays.
func TestDoNearerCallerDeadlineWins(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c := New(writeToken(t, "token-budget-parent", 0o600), testLogger())
	probe := &budgetProbe{}
	loopbackOf(t, c).http.Transport = probe

	if _, err := c.Do(ctx, "http://127.0.0.1:7443",
		ProxyRequest{Method: http.MethodPost, Path: "/v1/images/pull",
			Timeout: 15 * time.Minute}); err != nil {
		t.Fatalf("Do: %v", err)
	}
	if !probe.has || probe.remaining > 2*time.Second {
		t.Fatalf("budget = %s, want the caller's 2s", probe.remaining)
	}
}

// TestDoShortBudgetTimesOut keeps the failure classification: a per-call
// deadline that expires is ErrUpstreamTimeout (504), not an unavailable node.
func TestDoShortBudgetTimesOut(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer func() {
		close(release)
		srv.Close()
	}()

	c := New(writeToken(t, "token-budget-short", 0o600), testLogger())
	_, err := c.Do(context.Background(), srv.URL,
		ProxyRequest{Path: "/v1/files/roots", Timeout: 50 * time.Millisecond})
	if !errors.Is(err, ErrUpstreamTimeout) {
		t.Fatalf("err = %v, want ErrUpstreamTimeout", err)
	}
}

// TestDoLongBudgetOutlivesDefault is the long-action regression: a backend that
// takes longer than the 5s default answers normally once the call names its own
// budget.
func TestDoLongBudgetOutlivesDefault(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the 5s default budget")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(DefaultTimeout + 300*time.Millisecond)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(`{"ok":true,"data":{"status":"pulling"}}`))
	}))
	defer srv.Close()

	c := New(writeToken(t, "token-budget-long", 0o600), testLogger())
	resp, err := c.Do(context.Background(), srv.URL, ProxyRequest{
		Method: http.MethodPost, Path: "/v1/images/pull",
		Timeout: DefaultTimeout + 5*time.Second,
	})
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if resp.Status != http.StatusOK || len(resp.Body) == 0 {
		t.Fatalf("response = %d %q", resp.Status, resp.Body)
	}
}
