package api

// P3c: the BFF half of the certificate writes. POST issues or renews
// (sites.certificate.issue) and DELETE forgets the metadata (sites.certificate);
// both are entries in nodes_sites.go's table, and both are risk=write because
// neither destroys a site. This file pins the forwarded path, the approval tool
// and the passthrough.

import (
	"net/http"
	"testing"

	"saopanel/internal/bff"
)

// TestAgentSiteCertificateDelete pins one end-to-end proxy: address shape,
// agent path, approval, body and the agent's status passing through.
func TestAgentSiteCertificateDelete(t *testing.T) {
	resp := bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{"removed":true}}`),
		ContentType: "application/json; charset=utf-8",
	}
	client := &proxyBFF{resp: resp}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAgentSiteWrite(t, h, "alice", http.MethodDelete,
		"/api/nodes/n1/v1/sites/blog/certificates", "", map[string]string{
			"Idempotency-Key": "idem-cert-delete",
			"Cookie":          "saopanel_session=secret",
		})
	if rec.Code != resp.Status {
		t.Fatalf("status = %d, want %d: %s", rec.Code, resp.Status, rec.Body.String())
	}
	if client.calls != 1 || client.req.Method != http.MethodDelete ||
		client.req.Path != "/v1/sites/blog/certificates" {
		t.Fatalf("agent request = %s %s calls=%d", client.req.Method, client.req.Path, client.calls)
	}
	ap := client.req.Approval
	if ap == nil || ap.NodeID != "n1" || ap.Tool != bff.ApprovalToolSitesCertificate ||
		ap.Risk != bff.ApprovalRiskWrite || ap.Actor != "alice" {
		t.Fatalf("approval = %+v, want sites.certificate/write for n1 by alice", ap)
	}
	if len(client.req.BodyBytes) != 0 || client.req.Body != nil {
		t.Fatalf("body bytes = %q body = %v, want an empty buffered body",
			client.req.BodyBytes, client.req.Body)
	}
	if got := client.req.Header.Get("Idempotency-Key"); got != "idem-cert-delete" {
		t.Fatalf("idempotency-key = %q", got)
	}
	for _, name := range []string{"X-Approval-Token", "Cookie", "Origin"} {
		if v := client.req.Header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
	if rec.Body.String() != string(resp.Body) {
		t.Fatalf("body = %q, want %q", rec.Body.String(), resp.Body)
	}
}

// TestAgentSiteCertificateIssue pins the POST half: the agent path, the
// approval tool it names (sites.certificate.issue) and the risk class it mints
// (write, because the route installs a certificate and may add the HTTPS block,
// but destroys no resource). The body is the ACME inputs and passes through
// byte for byte.
func TestAgentSiteCertificateIssue(t *testing.T) {
	const body = `{"email":"ops@example.com"}`
	resp := bff.Response{
		Status: http.StatusOK,
		Body: []byte(`{"ok":true,"data":{"certificate":{"site_id":"blog",` +
			`"status":"valid","etag":"\"sitecert:blog:1\""}}}`),
		ETag:        `"sitecert:blog:1"`,
		ContentType: "application/json; charset=utf-8",
	}
	client := &proxyBFF{resp: resp}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAgentSiteWrite(t, h, "alice", http.MethodPost,
		"/api/nodes/n1/v1/sites/blog/certificates", body, map[string]string{
			"Idempotency-Key": "idem-cert-issue",
			"Content-Type":    "application/json",
			"Cookie":          "saopanel_session=secret",
		})
	if rec.Code != resp.Status {
		t.Fatalf("status = %d, want %d: %s", rec.Code, resp.Status, rec.Body.String())
	}
	if client.calls != 1 || client.req.Method != http.MethodPost ||
		client.req.Path != "/v1/sites/blog/certificates" {
		t.Fatalf("agent request = %s %s calls=%d", client.req.Method, client.req.Path, client.calls)
	}
	ap := client.req.Approval
	if ap == nil || ap.NodeID != "n1" || ap.Tool != bff.ApprovalToolSitesCertificateIssue ||
		ap.Risk != bff.ApprovalRiskWrite || ap.Actor != "alice" {
		t.Fatalf("approval = %+v, want sites.certificate.issue/write for n1 by alice", ap)
	}
	if string(client.req.BodyBytes) != body || client.req.Body != nil {
		t.Fatalf("body bytes = %q body = %v, want the buffered request body",
			client.req.BodyBytes, client.req.Body)
	}
	for name, want := range map[string]string{
		"Idempotency-Key": "idem-cert-issue", "Content-Type": "application/json",
	} {
		if got := client.req.Header.Get(name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"X-Approval-Token", "Cookie", "Origin"} {
		if v := client.req.Header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
	if got := rec.Header().Get("ETag"); got != resp.ETag {
		t.Fatalf("etag = %q, want %q", got, resp.ETag)
	}
	if rec.Body.String() != string(resp.Body) {
		t.Fatalf("body = %q, want %q", rec.Body.String(), resp.Body)
	}
}

// TestAgentSiteCertificateRoute covers the route table directly: the
// certificate shape is a write as POST (issue/renew) and DELETE (forget the
// metadata), each with its own tool, and "trash" keeps its reserved meaning (a
// trash entry, not a site called trash).
func TestAgentSiteCertificateRoute(t *testing.T) {
	for _, tc := range []struct {
		name, method, rest, tool, risk string
		ok                             bool
	}{
		{"issue post", http.MethodPost, "blog/certificates", "sites.certificate.issue", "write", true},
		{"delete", http.MethodDelete, "blog/certificates", "sites.certificate", "write", true},
		{"replace put", http.MethodPut, "blog/certificates", "", "", false},
		{"deeper path", http.MethodDelete, "blog/certificates/x", "", "", false},
		{"trash wins", http.MethodDelete, "trash/certificates", "sites.delete", "destructive", true},
		{"trash post wins", http.MethodPost, "trash/certificates", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route, ok := agentSiteWriteRoute(tc.method, tc.rest, false)
			if ok != tc.ok {
				t.Fatalf("%s %q ok = %v, want %v", tc.method, tc.rest, ok, tc.ok)
			}
			if ok && (route.tool != tc.tool || route.risk != tc.risk) {
				t.Fatalf("%s %q = %+v, want %s/%s", tc.method, tc.rest, route, tc.tool, tc.risk)
			}
		})
	}
}

// TestAgentSiteCertificateSettings pins PUT .../certificates/settings: the
// agent path, the approval (sites.update/write, because the agent runs the site
// update's six-step write) and the If-Match the route passes through untouched.
func TestAgentSiteCertificateSettings(t *testing.T) {
	const body = `{"force_https":true}`
	resp := bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{"id":"blog","force_https":true}}`),
		ETag:        `"site:blog:2"`,
		ContentType: "application/json; charset=utf-8",
	}
	client := &proxyBFF{resp: resp}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAgentSiteWrite(t, h, "alice", http.MethodPut,
		"/api/nodes/n1/v1/sites/blog/certificates/settings", body, map[string]string{
			"If-Match":        `"site:blog:1"`,
			"Idempotency-Key": "idem-cert-settings",
			"Content-Type":    "application/json",
			"Cookie":          "saopanel_session=secret",
		})
	if rec.Code != resp.Status {
		t.Fatalf("status = %d, want %d: %s", rec.Code, resp.Status, rec.Body.String())
	}
	if client.calls != 1 || client.req.Method != http.MethodPut ||
		client.req.Path != "/v1/sites/blog/certificates/settings" {
		t.Fatalf("agent request = %s %s calls=%d", client.req.Method, client.req.Path, client.calls)
	}
	ap := client.req.Approval
	if ap == nil || ap.NodeID != "n1" || ap.Tool != bff.ApprovalToolSitesUpdate ||
		ap.Risk != bff.ApprovalRiskWrite || ap.Actor != "alice" {
		t.Fatalf("approval = %+v, want sites.update/write for n1 by alice", ap)
	}
	if string(client.req.BodyBytes) != body || client.req.Body != nil {
		t.Fatalf("body bytes = %q body = %v, want the buffered request body",
			client.req.BodyBytes, client.req.Body)
	}
	for name, want := range map[string]string{
		"If-Match": `"site:blog:1"`, "Idempotency-Key": "idem-cert-settings",
		"Content-Type": "application/json",
	} {
		if got := client.req.Header.Get(name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"X-Approval-Token", "Cookie", "Origin"} {
		if v := client.req.Header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
	if got := rec.Header().Get("ETag"); got != resp.ETag {
		t.Fatalf("etag = %q, want %q", got, resp.ETag)
	}
	if rec.Body.String() != string(resp.Body) {
		t.Fatalf("body = %q, want %q", rec.Body.String(), resp.Body)
	}
}

// TestAgentSiteCertificateSettingsRouteOnlyPut pins the exact shape: only PUT
// on .../certificates/settings is a mutation, the bare certificate PUT stays
// refused (the agent has no such method), and "trash" keeps its reserved
// meaning.
func TestAgentSiteCertificateSettingsRouteOnlyPut(t *testing.T) {
	for _, tc := range []struct {
		name, method, rest, tool, risk string
		ok                             bool
	}{
		{"put settings", http.MethodPut, "blog/certificates/settings", "sites.update", "write", true},
		{"put certificate", http.MethodPut, "blog/certificates", "", "", false},
		{"post settings", http.MethodPost, "blog/certificates/settings", "", "", false},
		{"delete settings", http.MethodDelete, "blog/certificates/settings", "", "", false},
		{"deeper path", http.MethodPut, "blog/certificates/settings/x", "", "", false},
		{"trash wins", http.MethodPut, "trash/certificates/settings", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route, ok := agentSiteWriteRoute(tc.method, tc.rest, false)
			if ok != tc.ok {
				t.Fatalf("%s %q ok = %v, want %v", tc.method, tc.rest, ok, tc.ok)
			}
			if ok && (route.tool != tc.tool || route.risk != tc.risk) {
				t.Fatalf("%s %q = %+v, want %s/%s", tc.method, tc.rest, route, tc.tool, tc.risk)
			}
		})
	}
}
