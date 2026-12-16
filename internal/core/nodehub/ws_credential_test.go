package nodehub

// The /agent door with per-node credentials: shape is checked before the
// upgrade, the binding to a node_id only after the Hello names it, and the
// panel-wide token keeps working untouched.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/pkg/protocol"
)

// dialWithToken opens /agent with an arbitrary bearer. A 401 is a dial error,
// so the returned response is what a pre-upgrade refusal looks like.
func dialWithToken(t *testing.T, srv *httptest.Server, token string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	return websocket.DefaultDialer.Dial(wsURL(srv, "/agent"),
		http.Header{"Authorization": {"Bearer " + token}})
}

// mustDialWithToken is dialWithToken for the cases that must get past the
// upgrade.
func mustDialWithToken(t *testing.T, srv *httptest.Server, token string) *websocket.Conn {
	t.Helper()
	conn, resp, err := dialWithToken(t, srv, token)
	if err != nil {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		t.Fatalf("dial with a %d-byte bearer: %v (status %d)", len(token), err, code)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

// expectClose asserts the server ended the socket with a specific close code and
// sent no frame of its own first.
func expectClose(t *testing.T, conn *websocket.Conn, want int) {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var frame protocol.Frame
	if err := conn.ReadJSON(&frame); err == nil {
		t.Fatalf("frame = %+v, want close %d", frame, want)
	} else if ce, ok := err.(*websocket.CloseError); !ok || ce.Code != want {
		t.Fatalf("close = %v, want code %d", err, want)
	}
}

func sayHello(t *testing.T, conn *websocket.Conn, id, name string) {
	t.Helper()
	if err := conn.WriteJSON(protocol.Frame{Type: protocol.TypeHello, Hello: testHello(id, name)}); err != nil {
		t.Fatalf("write hello: %v", err)
	}
}

// TestAgentAcceptsNodeCredential is the happy path: a credential issued for a
// node attaches that node, and the Hello promotes the pending row it was
// reserved under.
func TestAgentAcceptsNodeCredential(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	ctx := context.Background()
	if _, err := reg.Create(ctx, CreateInput{NodeID: "node-1", Name: "web-1"}); err != nil {
		t.Fatalf("create node: %v", err)
	}
	token, _ := mustCredential(t, reg, "node-1")
	h, srv := registryHub(t, reg, newClock(time.Now()))

	conn := mustDialWithToken(t, srv, token)
	sayHello(t, conn, "node-1", "web-1")
	welcome := readFrame(t, conn)
	if welcome.Type != protocol.TypeWelcome || welcome.Welcome == nil || welcome.Welcome.NodeID != "node-1" {
		t.Fatalf("frame = %+v, want welcome for node-1", welcome)
	}

	waitFor(t, func() bool {
		v, ok := h.View("node-1")
		return ok && v.Status == "online"
	}, "credential-authenticated node online")
	rec, ok := reg.Get("node-1")
	if !ok || rec.Status != NodeStatusActive || rec.LastSeen == "" {
		t.Fatalf("row = %+v/%v, want active row with last_seen", rec, ok)
	}
}

// TestAgentCredentialRejectsWrongNode: a valid secret is refused when the Hello
// claims another id, and nothing is attached or written.
func TestAgentCredentialRejectsWrongNode(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	token, _ := mustCredential(t, reg, "node-1")
	h, srv := registryHub(t, reg, newClock(time.Now()))

	conn := mustDialWithToken(t, srv, token)
	sayHello(t, conn, "node-2", "web-2")
	expectClose(t, conn, closeUnauthorizedCode)

	if list := h.List(); len(list) != 0 {
		t.Fatalf("nodes = %+v, want none attached", list)
	}
	if rec, ok := reg.Get("node-2"); ok {
		t.Fatalf("node-2 row written despite refusal: %+v", rec)
	}
}

// TestAgentCredentialRejectsRevoked: revoking a node kills its live credential,
// so the next handshake never reaches attach even though the shape is valid.
func TestAgentCredentialRejectsRevoked(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	ctx := context.Background()
	token, _ := mustCredential(t, reg, "node-1")
	if err := reg.RevokeCredentials(ctx, "node-1"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	h, srv := registryHub(t, reg, newClock(time.Now()))

	conn := mustDialWithToken(t, srv, token)
	sayHello(t, conn, "node-1", "web-1")
	expectClose(t, conn, closeUnauthorizedCode)
	if _, ok := h.View("node-1"); ok {
		t.Fatal("revoked node attached")
	}
}

// TestAgentCredentialShapeIsTheOnlyPreAuth: a malformed nct_ never upgrades
// (401), while a well-formed but unknown secret upgrades and is then refused
// with 4401 — the same answer a wrong node gets, so the hash cannot be probed.
func TestAgentCredentialShapeIsTheOnlyPreAuth(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	_, srv := registryHub(t, reg, newClock(time.Now()))

	t.Run("malformed", func(t *testing.T) {
		// An empty body, a short body and a 43-character body outside the
		// base64url alphabet all fail the shape check, so none of them upgrades.
		for _, token := range []string{"nct_", "nct_short", "nct_" + strings.Repeat("!", 43)} {
			conn, resp, err := dialWithToken(t, srv, token)
			if err == nil {
				conn.Close()
				t.Fatalf("dial %q succeeded, want 401", token)
			}
			if resp == nil || resp.StatusCode != http.StatusUnauthorized {
				code := 0
				if resp != nil {
					code = resp.StatusCode
				}
				t.Fatalf("status = %d, want 401", code)
			}
		}
	})

	t.Run("unknown_secret", func(t *testing.T) {
		token, _, err := newIdentitySecret(credentialScheme)
		if err != nil {
			t.Fatal(err)
		}
		conn := mustDialWithToken(t, srv, token)
		sayHello(t, conn, "node-1", "web-1")
		expectClose(t, conn, closeUnauthorizedCode)
	})
}

// TestAgentCredentialNeedsRegistry: with no durable table there is nothing to
// bind a credential to, so it is refused before the upgrade instead of opening
// a socket that can never attach.
func TestAgentCredentialNeedsRegistry(t *testing.T) {
	_, srv := testHub(t, newClock(time.Now())) // registry deliberately nil
	token, _, err := newIdentitySecret(credentialScheme)
	if err != nil {
		t.Fatal(err)
	}
	conn, resp, err := dialWithToken(t, srv, token)
	if err == nil {
		conn.Close()
		t.Fatal("credential without a registry upgraded")
	}
	if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		t.Fatalf("status = %d, want 401", code)
	}
}

// TestAgentGlobalTokenUnchanged pins the existing behaviour on a registry-backed
// hub: the panel token still attaches a node without any credential row.
func TestAgentGlobalTokenUnchanged(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	h, srv := registryHub(t, reg, newClock(time.Now()))

	conn := mustDialWithToken(t, srv, "secret")
	sayHello(t, conn, "node-1", "web-1")
	if welcome := readFrame(t, conn); welcome.Type != protocol.TypeWelcome {
		t.Fatalf("frame = %+v, want welcome", welcome)
	}
	waitFor(t, func() bool {
		v, ok := h.View("node-1")
		return ok && v.Status == "online"
	}, "global-token node online")
}

// TestAgentEnrollmentIssuesCredential is the enrollment handshake: the token is
// consumed once, the node is attached, and Welcome carries the first nct_ that
// the agent will use from the next dial on.
func TestAgentEnrollmentIssuesCredential(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	ctx := context.Background()
	enrollment, e := mustEnroll(t, reg, "node-1", 20*time.Minute)
	h, srv := registryHub(t, reg, newClock(time.Now()))

	conn := mustDialWithToken(t, srv, enrollment)
	sayHello(t, conn, "node-1", "web-1")
	welcome := readFrame(t, conn)
	if welcome.Type != protocol.TypeWelcome || welcome.Welcome == nil || welcome.Welcome.NodeID != "node-1" {
		t.Fatalf("frame = %+v, want welcome for node-1", welcome)
	}
	credential := welcome.Welcome.Credential
	if !credentialShape(credential) {
		t.Fatalf("welcome credential = %q, want a formed nct_", credential)
	}

	waitFor(t, func() bool {
		v, ok := h.View("node-1")
		return ok && v.Status == "online"
	}, "enrolled node online")
	rec, ok := reg.Get("node-1")
	if !ok || rec.Status != NodeStatusActive {
		t.Fatalf("row = %+v/%v, want active", rec, ok)
	}
	if rec.CredentialEpoch == 0 || rec.CredentialPrefix != identityPrefix(credential, credentialScheme) {
		t.Fatalf("credential projection = epoch %d prefix %q", rec.CredentialEpoch, rec.CredentialPrefix)
	}
	if rec.Mode != "native" {
		t.Fatalf("enrolled node mode = %q, want native", rec.Mode)
	}
	if _, err := reg.VerifyCredential(ctx, credential, "node-1"); err != nil {
		t.Fatalf("issued credential does not verify: %v", err)
	}
	if got, err := reg.GetEnrollment(ctx, e.ID); err != nil || got.UsedAt.IsZero() {
		t.Fatalf("enrollment = %+v/%v, want consumed", got, err)
	}
	conn.Close()

	// The plaintext token is single use: a replay must be refused after the
	// Hello pins it to the same node, and it must never attach another session.
	replay := mustDialWithToken(t, srv, enrollment)
	sayHello(t, replay, "node-1", "web-1")
	expectClose(t, replay, closeUnauthorizedCode)

	// The issued nct_ is the credential the agent reconnects with; this path
	// must not mint yet another secret.
	reconnect := mustDialWithToken(t, srv, credential)
	sayHello(t, reconnect, "node-1", "web-1")
	if got := readFrame(t, reconnect); got.Type != protocol.TypeWelcome || got.Welcome.Credential != "" {
		t.Fatalf("reconnect welcome = %+v, want no new credential", got.Welcome)
	}
	waitFor(t, func() bool {
		v, ok := h.View("node-1")
		return ok && v.Status == "online"
	}, "credential-authenticated node online")
}

// TestAgentEnrollmentRejectsWrongNode: the token is bound to its node id, so a
// Hello naming another node is refused before attach, stays unconsumed, and can
// still be used by the node it was issued for.
func TestAgentEnrollmentRejectsWrongNode(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	ctx := context.Background()
	enrollment, e := mustEnroll(t, reg, "node-1", 20*time.Minute)
	h, srv := registryHub(t, reg, newClock(time.Now()))

	conn := mustDialWithToken(t, srv, enrollment)
	sayHello(t, conn, "node-2", "web-2")
	expectClose(t, conn, closeUnauthorizedCode)

	if rec, ok := reg.Get("node-2"); ok {
		t.Fatalf("node-2 row written despite refusal: %+v", rec)
	}
	if _, ok := reg.CurrentCredential("node-2"); ok {
		t.Fatal("credential issued for the wrong node")
	}
	if list := h.List(); len(list) != 0 {
		t.Fatalf("nodes = %+v, want none attached", list)
	}
	if got, err := reg.GetEnrollment(ctx, e.ID); err != nil || !got.UsedAt.IsZero() {
		t.Fatalf("enrollment = %+v/%v, want still usable after a node mismatch", got, err)
	}

	retry := mustDialWithToken(t, srv, enrollment)
	sayHello(t, retry, "node-1", "web-1")
	welcome := readFrame(t, retry)
	if welcome.Type != protocol.TypeWelcome || welcome.Welcome == nil || !credentialShape(welcome.Welcome.Credential) {
		t.Fatalf("retry welcome = %+v, want a formed nct_", welcome)
	}
}

// TestAgentEnrollmentShapeBeforeUpgrade: a malformed enr_ never upgrades (401),
// while a well-formed but unknown one upgrades and is refused with 4401.
func TestAgentEnrollmentShapeBeforeUpgrade(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	_, srv := registryHub(t, reg, newClock(time.Now()))

	for _, token := range []string{"enr_", "enr_short", "enr_" + strings.Repeat("!", 43)} {
		conn, resp, err := dialWithToken(t, srv, token)
		if err == nil {
			conn.Close()
			t.Fatalf("dial %q succeeded, want 401", token)
		}
		if resp == nil || resp.StatusCode != http.StatusUnauthorized {
			code := 0
			if resp != nil {
				code = resp.StatusCode
			}
			t.Fatalf("status = %d, want 401", code)
		}
	}

	unknown, _, err := newIdentitySecret(enrollScheme)
	if err != nil {
		t.Fatal(err)
	}
	conn := mustDialWithToken(t, srv, unknown)
	sayHello(t, conn, "node-1", "web-1")
	expectClose(t, conn, closeUnauthorizedCode)
}
