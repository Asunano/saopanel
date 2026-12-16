package dockerctl

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

func containerRows(n int) string {
	var b strings.Builder
	b.WriteByte('[')
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"Id":"id-%03d","Names":["ctr-%03d"],"Image":"nginx:1.27",`+
			`"State":"running","Labels":{"saopanel.managed":"true",`+
			`"saopanel.app":"demo","saopanel.version":"1.0.0-sao-r1"}}`, i, i)
	}
	b.WriteByte(']')
	return b.String()
}

func TestListContainersPageSearchAndCache(t *testing.T) {
	lists := 0
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1.45/containers/json" {
			t.Fatalf("unexpected request %s", r.URL.Path)
		}
		lists++
		_, _ = io.WriteString(w, containerRows(200))
	})
	ctx := context.Background()
	first, err := client.ListContainersPage(ctx, true, "", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if first.Total != 200 || len(first.Containers) != 50 || !first.HasMore ||
		first.Count != 200 || first.Containers[0].AppID != "demo" ||
		!first.Containers[0].Managed {
		t.Fatalf("first page = %+v", first)
	}
	second, err := client.ListContainersPage(ctx, true, "", 50, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Containers) != 50 || second.Containers[0].Name != "ctr-050" {
		t.Fatalf("second page = %+v", second.Containers)
	}
	search, err := client.ListContainersPage(ctx, true, "ctr-19", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if search.Total != 10 || len(search.Containers) != 10 {
		t.Fatalf("search = %+v", search)
	}
	if lists != 1 {
		t.Fatalf("daemon list calls = %d, want cache hit", lists)
	}
}

func TestListContainers200UnderOneSecond(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, containerRows(200))
	})
	start := time.Now()
	list, err := client.ListContainersPage(context.Background(), true, "", 50, 0)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if list.Total != 200 {
		t.Fatalf("total = %d", list.Total)
	}
	if elapsed >= time.Second {
		t.Fatalf("200-container first page took %s", elapsed)
	}
}

func TestDockerListCacheInvalidatedByWrite(t *testing.T) {
	lists := 0
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1.45/containers/json":
			lists++
			_, _ = io.WriteString(w, containerRows(1))
		case r.URL.Path == "/v1.45/containers/id-000/start":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Fatalf("unexpected request %s", r.URL.RequestURI())
		}
	})
	ctx := context.Background()
	if _, err := client.ListContainersPage(ctx, true, "", 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := client.StartContainer(ctx, "id-000"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.ListContainersPage(ctx, true, "", 0, 0); err != nil {
		t.Fatal(err)
	}
	if lists != 2 {
		t.Fatalf("daemon list calls = %d, want 2 after write invalidation", lists)
	}
}

func TestCreateContainerUsesAllowlistedEngineFields(t *testing.T) {
	var created map[string]any
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1.45/containers/create" ||
			r.URL.Query().Get("name") != "saopanel-demo-next" {
			t.Fatalf("unexpected create %s %s", r.Method, r.URL.RequestURI())
		}
		if r.Header.Get("Content-Type") != "application/json" {
			t.Fatalf("create content-type = %q", r.Header.Get("Content-Type"))
		}
		_ = json.NewDecoder(r.Body).Decode(&created)
		_, _ = io.WriteString(w, `{"Id":"newid","Warnings":[]}`)
	})
	id, err := client.CreateContainer(context.Background(), ContainerSpec{
		Name: "saopanel-demo-next", Image: "nginx:1.27",
		Env: []string{"TZ=UTC"}, Labels: map[string]string{protocol.DockerLabelManaged: "true"},
		Ports:   []PortBinding{{HostPort: 8080, ContainerPort: 80, Protocol: "tcp"}},
		Restart: "unless-stopped",
		Healthcheck: &Healthcheck{
			Test: []string{"CMD", "true"}, Interval: time.Second,
			Timeout: time.Second, Retries: 3, StartPeriod: time.Second,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if id != "newid" {
		t.Fatalf("id = %q", id)
	}
	encoded, _ := json.Marshal(created)
	if strings.Contains(string(encoded), "Privileged") ||
		strings.Contains(string(encoded), "NetworkMode") {
		t.Fatalf("create request leaked forbidden fields: %s", encoded)
	}
	host := created["HostConfig"].(map[string]any)
	bindings := host["PortBindings"].(map[string]any)["80/tcp"].([]any)
	if bindings[0].(map[string]any)["HostPort"] != "8080" {
		t.Fatalf("bindings = %+v", bindings)
	}
}

func TestWaitHealthyAndRename(t *testing.T) {
	polls := 0
	renamed := false
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1.45/containers/newid/json":
			polls++
			health := "starting"
			if polls > 1 {
				health = "healthy"
			}
			_, _ = fmt.Fprintf(w, `{"Id":"newid","Name":"/next","State":{"Status":"running",`+
				`"Running":true,"Health":{"Status":%q}},"Config":{"Image":"nginx:1.27",`+
				`"Labels":{"saopanel.managed":"true","saopanel.app":"demo"}}}`, health)
		case r.Method == http.MethodPost && r.URL.Path == "/v1.45/containers/newid/rename":
			if r.URL.Query().Get("name") != "saopanel-demo" {
				t.Fatalf("rename query = %s", r.URL.RawQuery)
			}
			renamed = true
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Fatalf("unexpected request %s", r.URL.RequestURI())
		}
	})
	client.sleep = func(context.Context, time.Duration) error { return nil }
	if err := client.WaitHealthy(context.Background(), "newid", time.Second); err != nil {
		t.Fatal(err)
	}
	if err := client.RenameContainer(context.Background(), "newid", "saopanel-demo"); err != nil {
		t.Fatal(err)
	}
	if !renamed || polls < 2 {
		t.Fatalf("renamed=%v polls=%d", renamed, polls)
	}
}

func TestImageAndNetworkListsArePagedAndSearched(t *testing.T) {
	imageCalls, networkCalls := 0, 0
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.45/images/json":
			imageCalls++
			_, _ = io.WriteString(w, `[
				{"Id":"sha256:a","RepoTags":["nginx:1.27"],"Size":10},
				{"Id":"sha256:b","RepoTags":["redis:7"],"Size":20},
				{"Id":"sha256:c","RepoTags":["nginx:1.28"],"Size":30}
			]`)
		case "/v1.45/containers/json":
			// P10 T11 attribution scan: no containers in this fixture.
			_, _ = io.WriteString(w, `[]`)
		case "/v1.45/networks":
			networkCalls++
			_, _ = io.WriteString(w, `[
				{"Id":"n1","Name":"bridge","Driver":"bridge"},
				{"Id":"n2","Name":"shop","Driver":"overlay","Containers":{"x":{"Name":"/web"}}}
			]`)
		default:
			t.Fatalf("unexpected request %s", r.URL.RequestURI())
		}
	})
	ctx := context.Background()
	images, err := client.ListImagesPage(ctx, "nginx", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if images.Total != 2 || len(images.Images) != 1 || images.Images[0].ID != "sha256:c" {
		t.Fatalf("images = %+v", images)
	}
	networks, err := client.ListNetworksPage(ctx, "web", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if networks.Total != 1 || networks.Networks[0].Name != "shop" {
		t.Fatalf("networks = %+v", networks)
	}
	if imageCalls != 1 || networkCalls != 1 {
		t.Fatalf("calls images=%d networks=%d", imageCalls, networkCalls)
	}
}

func TestContainerStateFilterIsAppliedBeforePaging(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `[
			{"Id":"a","Names":["web"],"State":"running"},
			{"Id":"b","Names":["db"],"State":"exited"},
			{"Id":"c","Names":["cache"],"State":"paused"}
		]`)
	})
	running, err := client.ListContainersPageState(context.Background(), true, "", "running", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if running.Total != 2 || len(running.Containers) != 2 {
		t.Fatalf("running = %+v", running)
	}
	stopped, err := client.ListContainersPageState(context.Background(), true, "", "stopped", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if stopped.Total != 1 || stopped.Containers[0].Name != "db" {
		t.Fatalf("stopped = %+v", stopped)
	}
}

func TestWaitHealthyRequiresASettleWindowWithoutHealthcheck(t *testing.T) {
	polls := 0
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		polls++
		_, _ = io.WriteString(w, `{"Id":"a","Name":"/a","State":{"Status":"running",`+
			`"Running":true},"Config":{"Image":"alpine:3.20"}}`)
	})
	now := time.Unix(100, 0)
	client.now = func() time.Time { return now }
	client.sleep = func(_ context.Context, d time.Duration) error {
		now = now.Add(d)
		return nil
	}
	if err := client.WaitHealthy(context.Background(), "a", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if polls < 5 {
		t.Fatalf("polls = %d, want at least one second of observation", polls)
	}
}

// TestStatusAndListAgreeOnRunningContainers keeps one predicate behind the
// overview counter and the list filter: a paused or restarting container is up
// on both surfaces.
func TestStatusAndListAgreeOnRunningContainers(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.45/containers/json":
			_, _ = io.WriteString(w, `[
				{"Id":"a","Names":["/up"],"State":"running"},
				{"Id":"b","Names":["/paused"],"State":"paused"},
				{"Id":"c","Names":["/restarting"],"State":"restarting"},
				{"Id":"d","Names":["/gone"],"State":"exited"}]`)
		case "/v1.45/images/json":
			_, _ = io.WriteString(w, `[]`)
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	})
	status, err := client.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	list, err := client.ListContainersPageState(context.Background(), true, "", "running", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if status.ContainersRunning != 3 || list.Count != 3 {
		t.Fatalf("overview = %d, list = %d: paused and restarting are up",
			status.ContainersRunning, list.Count)
	}
}
