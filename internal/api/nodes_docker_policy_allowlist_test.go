package api

// The container allowlist half of the v1 Docker policy (nodes_docker_policy.go):
// names, ids, the app-store labels, the batch stats read and the writes. The
// gates and the merged status live in nodes_docker_policy_test.go.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/bff"
	"saopanel/pkg/protocol"
)

// TestDockerV1AllowlistResolvesNames is the allowlist half of D1: a name in the
// list passes without an inspect, an id is resolved to its name, and a
// non-listed name is 403 before the proxied call.
func TestDockerV1AllowlistResolvesNames(t *testing.T) {
	policy := &DockerPolicy{Enabled: true, AllowedContainers: []string{"web", "job-*"}}
	t.Run("allowed name skips inspect", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{}}`)}}
		h := newDockerPolicyHandler(policy, client)
		rec := doDockerRole(t, h, "admin", http.MethodGet, "/api/v1/containers/web/logs", "")
		if rec.Code != http.StatusOK || client.calls != 1 || client.req.Path != "/v1/containers/web/logs" {
			t.Fatalf("status=%d calls=%d path=%q", rec.Code, client.calls, client.req.Path)
		}
	})
	t.Run("id resolves to an allowed name", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"name":"job-42"}}`)}}
		h := newDockerPolicyHandler(policy, client)
		rec := doDockerRole(t, h, "admin", http.MethodGet, "/api/v1/containers/abc123", "")
		if rec.Code != http.StatusOK || client.calls != 2 || client.req.Path != "/v1/containers/abc123" {
			t.Fatalf("status=%d calls=%d path=%q", rec.Code, client.calls, client.req.Path)
		}
	})
	t.Run("id resolves to a denied name", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"name":"secret"}}`)}}
		h := newDockerPolicyHandler(policy, client)
		rec := doDockerRole(t, h, "admin", http.MethodGet, "/api/v1/containers/abc123", "")
		if rec.Code != http.StatusForbidden || client.calls != 1 {
			t.Fatalf("status=%d calls=%d (%s)", rec.Code, client.calls, rec.Body)
		}
		if code := dockerErrorCode(t, rec); code != "permission_denied" {
			t.Fatalf("code = %q", code)
		}
	})
}

// TestDockerV1AllowlistResolvesIDPrefix keeps an id that happens to match a
// prefix entry from passing as a name: it is resolved first, so the allowlist
// decides on the container's real name.
func TestDockerV1AllowlistResolvesIDPrefix(t *testing.T) {
	prefixed := &DockerPolicy{Enabled: true, AllowedContainers: []string{"db*"}}
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/containers/db1234567890", ""},
		{http.MethodGet, "/api/v1/containers/db1234567890/logs?tail=10", ""},
		{http.MethodGet, "/api/v1/containers/db1234567890/stats", ""},
		{http.MethodPost, "/api/v1/containers/db1234567890/stop", ""},
		{http.MethodDelete, "/api/v1/containers/db1234567890?confirm=secret", ""},
	} {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"name":"secret","state":"running"}}`)}}
		h := newDockerPolicyHandler(prefixed, client)
		rec := doDockerRole(t, h, "admin", tc.method, tc.path, tc.body)
		if rec.Code != http.StatusForbidden || client.calls != 1 ||
			client.req.Path != "/v1/containers/db1234567890" {
			t.Fatalf("%s %s: status=%d calls=%d path=%q (%s)", tc.method, tc.path,
				rec.Code, client.calls, client.req.Path, rec.Body)
		}
		if code := dockerErrorCode(t, rec); code != "permission_denied" {
			t.Fatalf("%s %s: code = %q", tc.method, tc.path, code)
		}
	}
}

// TestDockerV1UnresolvableContainerForwardsAgentAnswer keeps an undecided write
// off the wire: a container the agent cannot describe is the agent's own
// answer, forwarded unchanged, and a transport failure is the inventory 504.
func TestDockerV1UnresolvableContainerForwardsAgentAnswer(t *testing.T) {
	policy := &DockerPolicy{Enabled: true, AllowedContainers: []string{"web", "job-*"}}
	notFound := bff.Response{Status: http.StatusNotFound, ContentType: "application/json",
		Body: []byte(`{"ok":false,"error":{"code":"docker_container_not_found","message":"Docker 对象不存在"}}`)}
	client := &proxyBFF{resp: notFound}
	h := newDockerPolicyHandler(policy, client)
	rec := doDockerRole(t, h, "admin", http.MethodPost, "/api/v1/containers/abc123/stop", "")
	if rec.Code != http.StatusNotFound || client.calls != 1 || rec.Body.String() != string(notFound.Body) {
		t.Fatalf("status=%d calls=%d body=%s", rec.Code, client.calls, rec.Body)
	}
	slow := &proxyBFF{err: bff.ErrUpstreamTimeout}
	h = newDockerPolicyHandler(policy, slow)
	rec = doDockerRole(t, h, "admin", http.MethodGet, "/api/v1/containers/abc123/logs", "")
	if rec.Code != http.StatusGatewayTimeout || slow.calls != 1 {
		t.Fatalf("timeout: status=%d calls=%d (%s)", rec.Code, slow.calls, rec.Body)
	}
}

func TestDockerV1CreateAllowlist(t *testing.T) {
	policy := &DockerPolicy{Enabled: true, AllowedContainers: []string{"web"}}
	t.Run("create allowed name", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusCreated,
			Body: []byte(`{"ok":true,"data":{"id":"i","name":"web","image":"nginx","started":true}}`)}}
		h := newDockerPolicyHandler(policy, client)
		rec := doDockerRole(t, h, "admin", http.MethodPost, "/api/v1/containers",
			`{"image":"nginx:alpine","name":"web"}`)
		if rec.Code != http.StatusCreated || client.calls != 1 {
			t.Fatalf("status=%d calls=%d (%s)", rec.Code, client.calls, rec.Body)
		}
	})
	t.Run("create denied name", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusCreated}}
		h := newDockerPolicyHandler(policy, client)
		rec := doDockerRole(t, h, "admin", http.MethodPost, "/api/v1/containers",
			`{"image":"nginx:alpine","name":"secret"}`)
		if rec.Code != http.StatusForbidden || client.calls != 0 {
			t.Fatalf("status=%d calls=%d (%s)", rec.Code, client.calls, rec.Body)
		}
	})
	t.Run("blank name is generated and checked", func(t *testing.T) {
		allowed := &DockerPolicy{Enabled: true, AllowedContainers: []string{"sp-*"}}
		client := &proxyBFF{resp: bff.Response{Status: http.StatusCreated,
			Body: []byte(`{"ok":true,"data":{"id":"i","name":"sp-x","image":"nginx","started":true}}`)}}
		h := newDockerPolicyHandler(allowed, client)
		rec := doDockerRole(t, h, "admin", http.MethodPost, "/api/v1/containers",
			`{"image":"nginx:alpine"}`)
		if rec.Code != http.StatusCreated || client.calls != 1 {
			t.Fatalf("status=%d calls=%d (%s)", rec.Code, client.calls, rec.Body)
		}
		var spec protocol.DockerCreateSpec
		if err := json.Unmarshal(client.req.BodyBytes, &spec); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(spec.Name, "sp-") || len(spec.Name) != len("sp-")+12 {
			t.Fatalf("forwarded name = %q, want the generated sp-<12 hex>", spec.Name)
		}
		if client.req.Approval == nil || client.req.Approval.Tool != "docker.container" {
			t.Fatalf("approval = %+v", client.req.Approval)
		}
	})
}

// TestDockerV1CreatePreservesUnknownFields keeps the closed vocabulary: a field
// outside DockerCreateSpec is the agent's 422, not something the panel silently
// drops while rewriting a blank name.
func TestDockerV1CreatePreservesUnknownFields(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusUnprocessableEntity}}
	h := newDockerPolicyHandler(&DockerPolicy{Enabled: true, AllowAll: true}, client)
	body := `{"image":"nginx:alpine","name":"web","privileged":true}`
	rec := doDockerRole(t, h, "admin", http.MethodPost, "/api/v1/containers", body)
	if rec.Code != http.StatusUnprocessableEntity || client.calls != 1 {
		t.Fatalf("status=%d calls=%d", rec.Code, client.calls)
	}
	if string(client.req.BodyBytes) != body {
		t.Fatalf("forwarded body = %q, want the original bytes", client.req.BodyBytes)
	}
}

// TestDockerV1LifecycleAllowlist covers the item writes: the list decides what
// the panel may mutate, including the new name of a rename. A rename resolves
// the container first, because an app-managed container must not be renamed.
func TestDockerV1LifecycleAllowlist(t *testing.T) {
	policy := &DockerPolicy{Enabled: true, AllowedContainers: []string{"web"}}
	t.Run("stop allowed", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{}}`)}}
		h := newDockerPolicyHandler(policy, client)
		rec := doDockerRole(t, h, "admin", http.MethodPost, "/api/v1/containers/web/stop", "")
		if rec.Code != http.StatusOK || client.calls != 1 {
			t.Fatalf("status=%d calls=%d", rec.Code, client.calls)
		}
	})
	t.Run("rename to denied name", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"name":"web"}}`)}}
		h := newDockerPolicyHandler(policy, client)
		rec := doDockerRole(t, h, "admin", http.MethodPost, "/api/v1/containers/web/rename",
			`{"name":"secret"}`)
		if rec.Code != http.StatusForbidden || client.calls != 1 ||
			client.req.Path != "/v1/containers/web" {
			t.Fatalf("status=%d calls=%d path=%q (%s)", rec.Code, client.calls, client.req.Path, rec.Body)
		}
	})
	t.Run("rename to allowed name", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"name":"web"}}`)}}
		h := newDockerPolicyHandler(&DockerPolicy{Enabled: true,
			AllowedContainers: []string{"web", "web-2"}}, client)
		rec := doDockerRole(t, h, "admin", http.MethodPost, "/api/v1/containers/web/rename",
			`{"name":"web-2"}`)
		if rec.Code != http.StatusOK || client.calls != 2 ||
			client.req.Path != "/v1/containers/web/rename" {
			t.Fatalf("status=%d calls=%d path=%q (%s)", rec.Code, client.calls, client.req.Path, rec.Body)
		}
	})
	t.Run("rename of an app-managed container is refused", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"name":"saopanel-demo","managed":true,"app_id":"demo"}}`)}}
		h := newDockerPolicyHandler(&DockerPolicy{Enabled: true, AllowAll: true}, client)
		rec := doDockerRole(t, h, "admin", http.MethodPost, "/api/v1/containers/saopanel-demo/rename",
			`{"name":"saopanel-demo2"}`)
		if rec.Code != http.StatusForbidden || client.calls != 1 ||
			client.req.Path != "/v1/containers/saopanel-demo" {
			t.Fatalf("status=%d calls=%d path=%q (%s)", rec.Code, client.calls, client.req.Path, rec.Body)
		}
		if code := dockerErrorCode(t, rec); code != "permission_denied" {
			t.Fatalf("code = %q", code)
		}
	})
}

// TestDockerV1ManagedAppContainer pins the module's second allowlist source on
// v1: a container this panel created for an installed app stays manageable even
// when its name is not in docker.allowed_containers (allowlist.go).
func TestDockerV1ManagedAppContainer(t *testing.T) {
	policy := &DockerPolicy{Enabled: true, AllowedContainers: []string{"web"}}
	for _, tc := range []struct{ method, path, body, wantPath string }{
		{http.MethodGet, "/api/v1/containers/abc", "", "/v1/containers/abc"},
		{http.MethodGet, "/api/v1/containers/abc/logs?tail=10", "", "/v1/containers/abc/logs"},
		{http.MethodGet, "/api/v1/containers/abc/stats", "", "/v1/containers/abc/stats"},
		{http.MethodPost, "/api/v1/containers/abc/start", "", "/v1/containers/abc/start"},
		{http.MethodPost, "/api/v1/containers/abc/stop", "", "/v1/containers/abc/stop"},
		{http.MethodDelete, "/api/v1/containers/abc?confirm=saopanel-demo", "",
			"/v1/containers/abc"},
	} {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"id":"abc","name":"saopanel-demo","managed":true,` +
				`"app_id":"demo","state":"running"}}`)}}
		h := newDockerPolicyHandler(policy, client)
		rec := doDockerRole(t, h, "admin", tc.method, tc.path, tc.body)
		if rec.Code != http.StatusOK || client.calls != 2 || client.req.Path != tc.wantPath {
			t.Fatalf("%s %s: status=%d calls=%d path=%q (%s)", tc.method, tc.path,
				rec.Code, client.calls, client.req.Path, rec.Body)
		}
	}
	// A container that is neither allowlisted nor app-managed stays refused.
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
		Body: []byte(`{"ok":true,"data":{"name":"other","managed":true,"app_id":""}}`)}}
	h := newDockerPolicyHandler(policy, client)
	rec := doDockerRole(t, h, "admin", http.MethodPost, "/api/v1/containers/other/stop", "")
	if rec.Code != http.StatusForbidden || client.calls != 1 {
		t.Fatalf("unmanaged: status=%d calls=%d (%s)", rec.Code, client.calls, rec.Body)
	}
}

// TestDockerV1BatchStatsAllowlist pins the batch stats read to the single
// container policy: every id is resolved, one denied id refuses the whole
// batch, and the "every running container" form needs allow_all.
func TestDockerV1BatchStatsAllowlist(t *testing.T) {
	t.Run("allowed id", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{}}`)}}
		h := newDockerPolicyHandler(&DockerPolicy{Enabled: true,
			AllowedContainers: []string{"web"}}, client)
		rec := doDockerRole(t, h, "admin", http.MethodGet, "/api/v1/docker/stats?ids=web", "")
		if rec.Code != http.StatusOK || client.calls != 1 || client.req.Path != "/v1/docker/stats" {
			t.Fatalf("status=%d calls=%d path=%q (%s)", rec.Code, client.calls, client.req.Path, rec.Body)
		}
	})
	t.Run("one denied id refuses the batch", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"name":"secret","state":"running"}}`)}}
		h := newDockerPolicyHandler(&DockerPolicy{Enabled: true,
			AllowedContainers: []string{"web"}}, client)
		rec := doDockerRole(t, h, "admin", http.MethodGet, "/api/v1/docker/stats?ids=web,abc123", "")
		if rec.Code != http.StatusForbidden || client.calls != 1 ||
			client.req.Path != "/v1/containers/abc123" {
			t.Fatalf("status=%d calls=%d path=%q (%s)", rec.Code, client.calls, client.req.Path, rec.Body)
		}
		if code := dockerErrorCode(t, rec); code != "permission_denied" {
			t.Fatalf("code = %q", code)
		}
	})
	t.Run("id matching a prefix entry is resolved", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"name":"secret","state":"running"}}`)}}
		h := newDockerPolicyHandler(&DockerPolicy{Enabled: true,
			AllowedContainers: []string{"db*"}}, client)
		rec := doDockerRole(t, h, "admin", http.MethodGet, "/api/v1/docker/stats?ids=db1234567890", "")
		if rec.Code != http.StatusForbidden || client.calls != 1 ||
			client.req.Path != "/v1/containers/db1234567890" {
			t.Fatalf("status=%d calls=%d path=%q (%s)", rec.Code, client.calls, client.req.Path, rec.Body)
		}
	})
	t.Run("empty ids under an allowlist", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{}}`)}}
		h := newDockerPolicyHandler(&DockerPolicy{Enabled: true,
			AllowedContainers: []string{"web"}}, client)
		rec := doDockerRole(t, h, "admin", http.MethodGet, "/api/v1/docker/stats", "")
		if rec.Code != http.StatusForbidden || client.calls != 0 {
			t.Fatalf("status=%d calls=%d (%s)", rec.Code, client.calls, rec.Body)
		}
	})
	t.Run("allow_all keeps the overview form", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{}}`)}}
		h := newDockerPolicyHandler(&DockerPolicy{Enabled: true, AllowAll: true}, client)
		rec := doDockerRole(t, h, "admin", http.MethodGet, "/api/v1/docker/stats", "")
		if rec.Code != http.StatusOK || client.calls != 1 || client.req.Path != "/v1/docker/stats" {
			t.Fatalf("status=%d calls=%d path=%q (%s)", rec.Code, client.calls, client.req.Path, rec.Body)
		}
	})
}
