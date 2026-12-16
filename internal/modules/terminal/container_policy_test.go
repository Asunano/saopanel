package terminal

// Container tickets are only one half of the allowlist: the docker module
// authorises before minting, and the socket re-checks before dialling. These
// tests pin the second half, including the fail-closed case where no policy was
// wired at all.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

type fakeContainerPolicy struct {
	allowed map[string]bool
	err     error
	checked []string
}

func (p *fakeContainerPolicy) AuthorizeContainer(_ context.Context, container string) error {
	p.checked = append(p.checked, container)
	if p.err != nil {
		return p.err
	}
	if p.allowed[container] {
		return nil
	}
	return errors.New("container " + container + " is not in the allowlist")
}

// mintContainerTicketViaServer mints one container ticket through the helper
// server. The target is the one the caller gave containerTicketServer.
func mintContainerTicketViaServer(t *testing.T, srv *httptest.Server, cookie string) string {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/container-ticket", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: cookie})
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("mint status = %d", res.StatusCode)
	}
	var body struct {
		Ticket string `json:"ticket"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Ticket == "" {
		t.Fatal("mint returned no ticket")
	}
	return body.Ticket
}

func TestContainerTicketRefusedWithoutPolicy(t *testing.T) {
	dialer := &fakeDialer{node: "n1"}
	m, _ := testModule(t, dialer)
	srv := containerTicketServer(t, m, "web-1", "bash")
	defer srv.Close()

	ticket := mintContainerTicketViaServer(t, srv, "sess")
	if _, wsRes, err := dialWS(t, srv.URL, ticket, "sess"); err == nil || wsRes.StatusCode != http.StatusForbidden {
		t.Fatalf("no policy = %v / %v", err, wsRes)
	}
	if dialer.lastTarget != "" {
		t.Fatalf("dialer reached %q without a container policy", dialer.lastTarget)
	}
}

func TestContainerTicketRefusedByPolicy(t *testing.T) {
	dialer := &fakeDialer{node: "n1"}
	m, _ := testModule(t, dialer)
	policy := &fakeContainerPolicy{allowed: map[string]bool{"web-1": true}}
	m.SetContainerPolicy(policy)
	srv := containerTicketServer(t, m, "other", "sh")
	defer srv.Close()

	ticket := mintContainerTicketViaServer(t, srv, "sess")
	if _, wsRes, err := dialWS(t, srv.URL, ticket, "sess"); err == nil || wsRes.StatusCode != http.StatusForbidden {
		t.Fatalf("disallowed container = %v / %v", err, wsRes)
	}
	if dialer.lastTarget != "" {
		t.Fatalf("dialer reached %q", dialer.lastTarget)
	}
	if len(policy.checked) != 1 || policy.checked[0] != "other" {
		t.Fatalf("policy checks = %v", policy.checked)
	}
}

func TestContainerTicketPolicyErrorRefuses(t *testing.T) {
	dialer := &fakeDialer{node: "n1"}
	m, _ := testModule(t, dialer)
	m.SetContainerPolicy(&fakeContainerPolicy{err: errors.New("docker disabled")})
	srv := containerTicketServer(t, m, "web-1", "sh")
	defer srv.Close()

	ticket := mintContainerTicketViaServer(t, srv, "sess")
	if _, wsRes, err := dialWS(t, srv.URL, ticket, "sess"); err == nil || wsRes.StatusCode != http.StatusForbidden {
		t.Fatalf("policy error = %v / %v", err, wsRes)
	}
	if dialer.lastTarget != "" {
		t.Fatalf("dialer reached %q", dialer.lastTarget)
	}
}

func TestContainerTicketAllowedByPolicy(t *testing.T) {
	dialer := &fakeDialer{node: "n1"}
	m, _ := testModule(t, dialer)
	m.SetContainerPolicy(&fakeContainerPolicy{allowed: map[string]bool{"web-1": true}})
	srv := containerTicketServer(t, m, "web-1", "bash")
	defer srv.Close()

	ticket := mintContainerTicketViaServer(t, srv, "sess")
	conn, _, err := dialWS(t, srv.URL, ticket, "sess")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if f := readFrame(t, conn); f.Type != "opened" || f.Target != "web-1" {
		t.Fatalf("opened = %#v", f)
	}
	if dialer.lastTarget != "web-1" {
		t.Fatalf("dialer got %q", dialer.lastTarget)
	}
}
