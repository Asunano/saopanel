package exec

// The container and appstore skills against the agent's routes.

import (
	"net/http"
	"strings"
	"testing"
)

func TestDockerAndAppstoreToolsMapToAgentRoutes(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	if _, err := ts.invoke(t, "docker.container.create",
		`{"image":"nginx:1.27","name":"web","ports":["8080:80"]}`); err != nil {
		t.Fatal(err)
	}
	if c := l.last(); c.path != "/v1/containers" || c.approval.Tool != "docker.container" {
		t.Fatalf("container create = %s %+v", c.path, c.approval)
	}
	if _, err := ts.invoke(t, "docker.image.pull", `{"reference":"nginx:1.27"}`); err != nil {
		t.Fatal(err)
	}
	if c := l.last(); c.path != "/v1/images/pull" || c.approval.Tool != "docker.image.pull" {
		t.Fatalf("pull = %s %+v", c.path, c.approval)
	}
	if _, err := ts.invoke(t, "appstore.install", `{"id":"wordpress"}`); err != nil {
		t.Fatal(err)
	}
	if c := l.last(); c.path != "/v1/apps/wordpress/install" || c.approval.Tool != "apps.install" {
		t.Fatalf("install = %s %+v", c.path, c.approval)
	}
}

func TestContainerUpdateRecreatesInOrder(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	_, err := ts.invoke(t, "docker.container.update",
		`{"name":"web","spec":{"image":"nginx:1.28","ports":["8080:80"]}}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.calls) != 3 {
		t.Fatalf("update made %d calls, want pull/remove/create", len(l.calls))
	}
	pull, remove, create := l.calls[0], l.calls[1], l.calls[2]
	if pull.path != "/v1/images/pull" || pull.approval.Tool != "docker.image.pull" {
		t.Fatalf("pull = %s %+v", pull.path, pull.approval)
	}
	if remove.method != http.MethodDelete || remove.path != "/v1/containers/web" ||
		remove.query != "confirm=web" || remove.approval.Risk != "destructive" {
		t.Fatalf("remove = %+v", remove)
	}
	if create.path != "/v1/containers" || create.approval.Tool != "docker.container" {
		t.Fatalf("create = %s %+v", create.path, create.approval)
	}
}

func TestContainerUpdateRejectsInjectedPathSegment(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	// "?force=true" would become a second query parameter on the remove route,
	// and force is not part of the approval hash.
	_, err := ts.invoke(t, "docker.container.update",
		`{"name":"web","container_id":"abc?force=true&confirm=abc&zz=","spec":{"image":"nginx:1.28"}}`)
	if err == nil || !strings.Contains(err.Error(), "container_id") {
		t.Fatalf("injected container_id = %v", err)
	}
	if len(l.calls) != 0 {
		t.Fatalf("an invalid remove id still reached the node: %+v", l.calls)
	}
	// The name becomes the path segment when container_id is omitted.
	_, err = ts.invoke(t, "docker.container.update",
		`{"name":"web?force=true","spec":{"image":"nginx:1.28"}}`)
	if err == nil || !strings.Contains(err.Error(), "name") {
		t.Fatalf("injected name = %v", err)
	}
	if len(l.calls) != 0 {
		t.Fatalf("an invalid remove name still reached the node: %+v", l.calls)
	}
}
