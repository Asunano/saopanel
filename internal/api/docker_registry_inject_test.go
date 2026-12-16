package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/bff"
	"saopanel/internal/core/dockerregistry"
	"saopanel/internal/core/store"
)

func newInjectHandler(t *testing.T) (http.Handler, *proxyBFF, dockerregistry.View) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(context.Background(), filepath.Join(dir, "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := dockerregistry.New(db.SQL(), filepath.Join(dir, "state", "secrets", "docker-registry.key"))
	view, err := reg.Put(context.Background(), "", dockerregistry.Input{
		URL: "registry.example.com:5000", Username: "deploy", Password: "p@ss", Actor: "a",
	})
	if err != nil {
		t.Fatal(err)
	}
	client := &proxyBFF{resp: bff.Response{
		Status: http.StatusAccepted, Body: []byte(`{"ok":true,"data":{}}`),
		ContentType: "application/json",
	}}
	h := New(Options{
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		DevMode:    true,
		Nodes:      newProxyNodes(),
		BFF:        client,
		Docker:     &DockerPolicy{Enabled: true, AllowAll: true},
		Registries: reg,
	})
	return h, client, view
}

func bodyFields(t *testing.T, raw []byte) map[string]string {
	t.Helper()
	var fields map[string]string
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("body %q: %v", raw, err)
	}
	return fields
}

// TestPullStartInjectsSavedCredential is the panel half of T3: the browser sends
// only the reference, the panel adds the saved pair, the approval hashes the
// rewritten body and the agent receives no registry id.
func TestPullStartInjectsSavedCredential(t *testing.T) {
	h, client, _ := newInjectHandler(t)
	rec := doAgentWriteAs(t, h, "alice", http.MethodPost, "/api/v1/images/pull/start",
		`{"reference":"registry.example.com:5000/team/app:1.0"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	fields := bodyFields(t, client.req.BodyBytes)
	if fields["reference"] != "registry.example.com:5000/team/app:1.0" ||
		fields["username"] != "deploy" || fields["password"] != "p@ss" {
		t.Fatalf("forwarded body = %v", fields)
	}
	if client.req.Approval == nil || client.req.Approval.Tool != "docker.image.pull" {
		t.Fatalf("approval = %+v", client.req.Approval)
	}
}

func TestPullStartLeavesPublicImageAnonymous(t *testing.T) {
	h, client, _ := newInjectHandler(t)
	original := `{"reference":"alpine:3.20"}`
	rec := doAgentWriteAs(t, h, "alice", http.MethodPost, "/api/v1/images/pull/start", original)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if got := string(client.req.BodyBytes); got != original {
		t.Fatalf("anonymous body = %q, want %q", got, original)
	}
}

func TestPushReplacesRegistryIDWithCredential(t *testing.T) {
	h, client, view := newInjectHandler(t)
	body := `{"reference":"registry.example.com:5000/team/app:1.0","registry_id":"` + view.ID + `"}`
	rec := doAgentWriteAs(t, h, "alice", http.MethodPost, "/api/v1/images/push", body)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	fields := bodyFields(t, client.req.BodyBytes)
	if _, ok := fields["registry_id"]; ok {
		t.Fatalf("registry id reached the agent: %v", fields)
	}
	if fields["username"] != "deploy" || fields["password"] != "p@ss" {
		t.Fatalf("forwarded body = %v", fields)
	}
	if strings.Contains(rec.Body.String(), "p@ss") {
		t.Fatalf("response leaked the password: %s", rec.Body)
	}
}

func TestPushUnknownRegistryIDIsRefused(t *testing.T) {
	h, client, _ := newInjectHandler(t)
	rec := doAgentWriteAs(t, h, "alice", http.MethodPost, "/api/v1/images/push",
		`{"reference":"registry.example.com:5000/team/app:1.0","registry_id":"nope"}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d", client.calls)
	}
}

// The daemon sends the injected pair to the registry the reference names, so a
// saved row for another host must be refused before the agent runs.
func TestPushRefusesRegistryFromAnotherHost(t *testing.T) {
	h, client, view := newInjectHandler(t)
	body := `{"reference":"ghcr.io/team/app:1.0","registry_id":"` + view.ID + `"}`
	rec := doAgentWriteAs(t, h, "alice", http.MethodPost, "/api/v1/images/push", body)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if code := decodedErrorCode(t, rec); code != "registry_mismatch" {
		t.Fatalf("code = %q", code)
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}
	if strings.Contains(rec.Body.String(), "p@ss") {
		t.Fatalf("refusal leaked the password: %s", rec.Body)
	}
}

// saveRegistry stores one credential through the panel API and returns its id.
func saveRegistry(t *testing.T, h http.Handler, body string) string {
	t.Helper()
	rec := doRegistry(t, h, http.MethodPost, "/api/v1/docker/registries", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", rec.Code, rec.Body)
	}
	var one dockerRegistryOne
	if err := json.Unmarshal(rec.Body.Bytes(), &one); err != nil {
		t.Fatal(err)
	}
	return one.Registry.ID
}

// saveHubCredential puts a password on the builtin Docker Hub row.
func saveHubCredential(t *testing.T, h http.Handler) {
	t.Helper()
	rec := doRegistry(t, h, http.MethodPut, "/api/v1/docker/registries/docker.io",
		`{"url":"docker.io","username":"hub","password":"hubpass"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("hub credential = %d: %s", rec.Code, rec.Body)
	}
}

// A reference without a registry host is a Docker Hub name to the daemon, so
// the Hub row's credential is the one a push of `myuser/app:1.0` needs.
func TestPushInjectsHubCredentialForUnqualifiedReference(t *testing.T) {
	for _, reference := range []string{
		"myuser/app:1.0", "app:1.0", "alpine:3.20", "library/nginx:1.27",
		"docker.io/myuser/app:1.0", "index.docker.io/myuser/app:1.0",
	} {
		t.Run(reference, func(t *testing.T) {
			h, client, _ := newInjectHandler(t)
			saveHubCredential(t, h)
			body := `{"reference":"` + reference + `","registry_id":"docker.io"}`
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, "/api/v1/images/push", body)
			if rec.Code != http.StatusAccepted {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body)
			}
			fields := bodyFields(t, client.req.BodyBytes)
			if fields["username"] != "hub" || fields["password"] != "hubpass" {
				t.Fatalf("forwarded body = %v", fields)
			}
		})
	}
}

// The same unqualified references paired with a private row are the mismatch:
// the daemon would send that row's password to Docker Hub.
func TestPushRefusesHubReferenceForPrivateRow(t *testing.T) {
	for _, reference := range []string{"myuser/app:1.0", "app:1.0", "nginx:1.27"} {
		t.Run(reference, func(t *testing.T) {
			h, client, view := newInjectHandler(t)
			body := `{"reference":"` + reference + `","registry_id":"` + view.ID + `"}`
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, "/api/v1/images/push", body)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body)
			}
			if code := decodedErrorCode(t, rec); code != "registry_mismatch" {
				t.Fatalf("code = %q", code)
			}
			if client.calls != 0 {
				t.Fatalf("bff calls = %d, want 0", client.calls)
			}
		})
	}
}

// A reference that names its registry in the first component still matches the
// row with the same address.
func TestPushInjectsLocalhostCredential(t *testing.T) {
	h, client, _ := newInjectHandler(t)
	id := saveRegistry(t, h, `{"url":"localhost:5000","username":"local","password":"localpass"}`)
	body := `{"reference":"localhost:5000/app:1.0","registry_id":"` + id + `"}`
	rec := doAgentWriteAs(t, h, "alice", http.MethodPost, "/api/v1/images/push", body)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	fields := bodyFields(t, client.req.BodyBytes)
	if fields["username"] != "local" || fields["password"] != "localpass" {
		t.Fatalf("forwarded body = %v", fields)
	}
}
