package dockerctl

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

type fakeDocker struct {
	t        *testing.T
	requests []string
	handle   func(http.ResponseWriter, *http.Request)
}

func newFakeClient(t *testing.T, handle func(http.ResponseWriter, *http.Request)) (*Client, *fakeDocker) {
	t.Helper()
	fake := &fakeDocker{t: t, handle: handle}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.requests = append(fake.requests, r.Method+" "+r.URL.RequestURI())
		if r.URL.Path == "/version" {
			_, _ = io.WriteString(w, `{"Version":"27.0.0","ApiVersion":"1.45"}`)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/v1.45/") {
			t.Errorf("request path %q does not carry the probed API version", r.URL.Path)
		}
		fake.handle(w, r)
	}))
	t.Cleanup(srv.Close)
	return NewClient(Options{BaseURL: srv.URL, HTTPClient: srv.Client()}), fake
}

func TestListContainersProjectsComposeLabels(t *testing.T) {
	client, fake := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1.45/containers/json" || r.URL.Query().Get("all") != "1" {
			t.Errorf("unexpected request %s", r.URL.RequestURI())
		}
		_, _ = io.WriteString(w, `[{
			"Id":"abc","Names":["/web-1"],"Image":"nginx:1.27","ImageID":"sha256:img",
			"Command":"nginx","Created":1700000000,"State":"running","Status":"Up",
			"Ports":[{"PrivatePort":80,"PublicPort":8080,"Type":"tcp","IP":"0.0.0.0"}],
			"Labels":{
				"com.docker.compose.project":"shop",
				"com.docker.compose.service":"web",
				"com.docker.compose.project.working_dir":"/srv/shop",
				"com.docker.compose.project.config_files":"/srv/shop/compose.yml,/srv/shop/override.yml"
			}
		}]`)
	})
	list, err := client.ListContainers(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	if list.Count != 1 || list.Containers[0].Name != "web-1" ||
		list.Containers[0].ComposeProject != "shop" ||
		list.Containers[0].ComposeService != "web" ||
		list.Containers[0].ComposeWorkingDir != "/srv/shop" ||
		len(list.Containers[0].ComposeConfigFiles) != 2 ||
		list.Containers[0].Ports[0].PublicPort != 8080 {
		t.Fatalf("list = %+v", list)
	}
	if len(fake.requests) < 2 {
		t.Fatalf("requests = %v", fake.requests)
	}
}

func TestStatusProbesVersionAndCounts(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.45/containers/json":
			_, _ = io.WriteString(w, `[
				{"Id":"a","Names":["web"],"State":"running","Labels":{"com.docker.compose.project":"demo"}},
				{"Id":"b","Names":["db"],"State":"exited"}
			]`)
		case "/v1.45/images/json":
			_, _ = io.WriteString(w, `[{"Id":"sha256:img","RepoTags":["nginx:1.27"],"Size":10}]`)
		default:
			t.Errorf("unexpected request %s", r.URL.RequestURI())
		}
	})
	status, err := client.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if status.Version != "27.0.0" || status.APIVersion != "1.45" ||
		status.ContainersTotal != 2 || status.ContainersRunning != 1 ||
		status.Images != 1 || status.ComposeProjects != 1 {
		t.Fatalf("status = %+v", status)
	}
}

func TestLifecycleAcceptsNotModified(t *testing.T) {
	client, fake := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1.45/containers/web/start" {
			t.Errorf("unexpected request %s", r.URL.RequestURI())
		}
		w.WriteHeader(http.StatusNotModified)
	})
	got, err := client.Lifecycle(context.Background(), protocol.DockerActionStart, "web")
	if err != nil {
		t.Fatal(err)
	}
	if got.Action != protocol.DockerActionStart || got.ID != "web" {
		t.Fatalf("action = %+v", got)
	}
	found := false
	for _, req := range fake.requests {
		if req == "POST /v1.45/containers/web/start" {
			found = true
		}
	}
	if !found {
		t.Fatalf("requests = %v", fake.requests)
	}
}

func TestInspectProjectsRedactedEnvironmentAndSafeFields(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{
			"Id":"abc","Name":"/web","Created":"2023-11-14T22:13:20Z",
			"Image":"sha256:img","Platform":"linux","RestartCount":2,
			"State":{"Status":"running","Pid":42,"ExitCode":0},
			"Config":{"Image":"nginx:1.27","Cmd":["nginx","-g","daemon off;"],
				"Entrypoint":["/docker-entrypoint.sh"],
				"Env":["SECRET_TOKEN=do-not-leak","PATH=/usr/bin:/bin","DATABASE_URL=postgres://app:pw@db/app"],
				"Labels":{"com.docker.compose.project":"shop"}},
			"HostConfig":{"RestartPolicy":{"Name":"always","MaximumRetryCount":3}},
			"NetworkSettings":{"Networks":{"bridge":{}}},
			"Mounts":[{"Type":"bind","Source":"/srv/shop","Destination":"/app","RW":true}]
		}`)
	})
	detail, err := client.InspectContainer(context.Background(), "web")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"do-not-leak", "postgres://app:pw", "app:pw@db"} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("inspect leaked %q: %s", leak, raw)
		}
	}
	if detail.Name != "web" || detail.ComposeProject != "shop" ||
		detail.PID != 42 || detail.RestartCount != 2 ||
		len(detail.Mounts) != 1 || len(detail.Networks) != 1 {
		t.Fatalf("detail = %+v", detail)
	}
	env := map[string]protocol.DockerEnvVar{}
	for _, item := range detail.Env {
		env[item.Name] = item
	}
	if item := env["SECRET_TOKEN"]; !item.Redacted || item.Value != "******" {
		t.Fatalf("SECRET_TOKEN = %+v", item)
	}
	if item := env["DATABASE_URL"]; !item.Redacted {
		t.Fatalf("DATABASE_URL = %+v", item)
	}
	if item := env["PATH"]; item.Redacted || item.Value != "/usr/bin:/bin" {
		t.Fatalf("PATH = %+v", item)
	}
}

func TestLogsDemuxAndCap(t *testing.T) {
	payload := append(dockerFrame(1, "hello\n"), dockerFrame(2, "oops\n")...)
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("tail") != "200" || r.URL.Query().Get("stdout") != "1" ||
			r.URL.Query().Get("stderr") != "1" {
			t.Errorf("query = %s", r.URL.RawQuery)
		}
		_, _ = w.Write(payload)
	})
	logs, err := client.Logs(context.Background(), "web", 200, false)
	if err != nil {
		t.Fatal(err)
	}
	if logs.Logs != "hello\noops\n" || logs.Bytes != len(logs.Logs) || logs.Truncated {
		t.Fatalf("logs = %+v", logs)
	}
}

func TestLogsAreCappedAt512KiB(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat("x", maxLogBytes+128))
	})
	logs, err := client.Logs(context.Background(), "web", 5000, false)
	if err != nil {
		t.Fatal(err)
	}
	if !logs.Truncated || logs.Bytes != maxLogBytes || len(logs.Logs) != maxLogBytes {
		t.Fatalf("truncated=%v bytes=%d len=%d", logs.Truncated, logs.Bytes, len(logs.Logs))
	}
}

func TestStatsUsesDockerCPUFormula(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("stream") != "false" {
			t.Errorf("stats must be one-shot: %s", r.URL.RawQuery)
		}
		_, _ = io.WriteString(w, `{
			"id":"abc","name":"/web",
			"cpu_stats":{"cpu_usage":{"total_usage":200,"percpu_usage":[100,100]},"system_cpu_usage":2000,"online_cpus":2},
			"precpu_stats":{"cpu_usage":{"total_usage":100},"system_cpu_usage":1000},
			"memory_stats":{"usage":512,"limit":1024},
			"pids_stats":{"current":3},
			"networks":{"eth0":{"rx_bytes":10,"tx_bytes":20}},
			"blkio_stats":{"io_service_bytes_recursive":[{"op":"read","value":7},{"op":"write","value":9}]}
		}`)
	})
	stats, err := client.Stats(context.Background(), "web")
	if err != nil {
		t.Fatal(err)
	}
	if stats.CPUPercent != 20 || stats.MemoryPercent != 50 || stats.PIDs != 3 ||
		stats.NetworkRX != 10 || stats.NetworkTX != 20 ||
		stats.BlockRead != 7 || stats.BlockWrite != 9 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestImagePullQueryAndPruneConfirmation(t *testing.T) {
	pullHit := false
	client, fake := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.45/images/create":
			pullHit = true
			if r.URL.Query().Get("fromImage") != "registry.example.com/team/app" ||
				r.URL.Query().Get("tag") != "1.0" {
				t.Errorf("pull query = %s", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, "{\"status\":\"Pulling\"}\n{\"status\":\"Downloaded\",\"aux\":{\"ID\":\"sha256:1\"}}\n")
		case "/v1.45/images/prune":
			_, _ = io.WriteString(w, `{"ImagesDeleted":[{"Deleted":"sha256:a"}],"SpaceReclaimed":42}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	})
	pulled, err := client.Pull(context.Background(), "registry.example.com/team/app:1.0")
	if err != nil || !pullHit || pulled.Status != "Downloaded" || pulled.ID != "sha256:1" {
		t.Fatalf("pull = %+v err=%v", pulled, err)
	}
	if _, err := client.Prune(context.Background(), "prune"); CodeOf(err) != protocol.CodeDockerConfirmInvalid {
		t.Fatalf("lowercase prune confirm = %v", err)
	}
	pruned, err := client.Prune(context.Background(), "PRUNE")
	if err != nil || pruned.SpaceReclaimed != 42 || len(pruned.Deleted) != 1 {
		t.Fatalf("prune = %+v err=%v", pruned, err)
	}
	if len(fake.requests) != 3 {
		t.Fatalf("requests = %v", fake.requests)
	}
}

func TestErrorMappingAndNormalization(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "daemon secret /etc/passwd", http.StatusNotFound)
	})
	_, err := client.InspectContainer(context.Background(), "missing")
	if CodeOf(err) != protocol.CodeDockerContainerNotFound {
		t.Fatalf("not found = %v", err)
	}
	if strings.Contains(err.Error(), "passwd") {
		t.Fatalf("daemon body leaked: %v", err)
	}
	if _, err := NormalizeContainerRef("bad/name"); CodeOf(err) != protocol.CodeDockerContainerInvalid {
		t.Fatalf("container normalization = %v", err)
	}
	if _, err := NormalizeImageRef("../evil"); CodeOf(err) != protocol.CodeDockerImageInvalid {
		t.Fatalf("image normalization = %v", err)
	}
	req := protocol.DockerManageRequest{Action: protocol.DockerActionPS, ID: "x"}
	if err := NormalizeManageRequest(&req); CodeOf(err) != protocol.CodeDockerRequestInvalid {
		t.Fatalf("irrelevant field = %v", err)
	}
	req = protocol.DockerManageRequest{Action: protocol.DockerActionPull, Reference: "alpine:3.20", Tail: 10}
	if err := NormalizeManageRequest(&req); CodeOf(err) != protocol.CodeDockerRequestInvalid {
		t.Fatalf("irrelevant tail = %v", err)
	}
}

func TestImageRemoveTypedConfirm(t *testing.T) {
	deleted := false
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet &&
			r.URL.EscapedPath() == "/v1.45/images/registry.example.com%2Fteam%2Fapp:1.0/json":
			_, _ = io.WriteString(w, `{"Id":"sha256:1","RepoTags":["registry.example.com/team/app:1.0"]}`)
		case r.Method == http.MethodDelete:
			deleted = true
			_, _ = io.WriteString(w, `[{"Deleted":"sha256:1"}]`)
		default:
			t.Errorf("unexpected request %s", r.URL.RequestURI())
		}
	})
	_, err := client.RemoveImage(context.Background(), "registry.example.com/team/app:1.0", "wrong", false)
	if CodeOf(err) != protocol.CodeDockerConfirmInvalid || deleted {
		t.Fatalf("wrong confirm = %v deleted=%v", err, deleted)
	}
	got, err := client.RemoveImage(context.Background(), "registry.example.com/team/app:1.0",
		"registry.example.com/team/app:1.0", false)
	if err != nil || !deleted || len(got.Deleted) != 1 {
		t.Fatalf("remove = %+v err=%v", got, err)
	}
	encoded := url.PathEscape("registry.example.com/team/app:1.0")
	if encoded != "registry.example.com%2Fteam%2Fapp:1.0" {
		t.Fatalf("PathEscape changed: %q", encoded)
	}
}

func TestComposeUpDownStartsAndStopsWithoutRemoval(t *testing.T) {
	client, fake := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1.45/containers/json":
			_, _ = io.WriteString(w, `[
				{"Id":"a","Names":["demo-web-1"],"State":"exited","Labels":{"com.docker.compose.project":"demo","com.docker.compose.service":"web"}},
				{"Id":"b","Names":["demo-db-1"],"State":"running","Labels":{"com.docker.compose.project":"demo","com.docker.compose.service":"db"}}
			]`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1.45/containers/a/start":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/v1.45/containers/b/stop":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s", r.URL.RequestURI())
		}
	})
	up, err := client.ComposeAction(context.Background(), protocol.DockerActionComposeUp, "demo", "demo")
	if err != nil || len(up.Started) != 1 || up.Started[0] != "demo-web-1" {
		t.Fatalf("up = %+v err=%v", up, err)
	}
	down, err := client.ComposeAction(context.Background(), protocol.DockerActionComposeDown, "demo", "demo")
	if err != nil || len(down.Stopped) != 1 || down.Stopped[0] != "demo-db-1" {
		t.Fatalf("down = %+v err=%v", down, err)
	}
	for _, req := range fake.requests {
		if strings.HasPrefix(req, "DELETE ") {
			t.Fatalf("compose action removed something: %v", fake.requests)
		}
	}
}

func dockerFrame(stream byte, body string) []byte {
	out := make([]byte, 8+len(body))
	out[0] = stream
	binary.BigEndian.PutUint32(out[4:8], uint32(len(body)))
	copy(out[8:], body)
	return out
}
