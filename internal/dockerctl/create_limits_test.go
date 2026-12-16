package dockerctl

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func TestCreateLimitsBoundaries(t *testing.T) {
	cases := []struct {
		name    string
		network string
		memory  int64
		nano    int64
		wantOK  bool
	}{
		{"no limits", "", 0, 0, true},
		{"minimum", "", 6 << 20, 10_000_000, true},
		{"below minimum", "", 5 << 20, 10_000_000, false},
		{"too large", "", 1<<40 + 1, 10_000_000, false},
		{"too few nano", "", 6 << 20, 9_999_999, false},
		{"too many nano", "", 6 << 20, 64_000_000_001, false},
		{"half configured", "", 6 << 20, 0, false},
		{"host network", "host", 0, 0, false},
		{"none network", "none", 0, 0, false},
		{"user network", "shop-net", 0, 0, true},
		{"bad network", "bad/name", 0, 0, false},
	}
	for _, tc := range cases {
		spec := protocol.DockerCreateSpec{
			Image: "nginx:alpine", Network: tc.network,
			MemoryBytes: tc.memory, NanoCPUs: tc.nano,
		}
		err := NormalizeCreateSpec(&spec)
		if (err == nil) != tc.wantOK {
			t.Fatalf("%s: err = %v wantOK=%v", tc.name, err, tc.wantOK)
		}
	}
}

func TestCreateBodyCarriesNetworkAndLimits(t *testing.T) {
	body, err := containerCreateBody(ContainerSpec{
		Name: "web", Image: "nginx:alpine", Network: "shop-net",
		MemoryBytes: 268435456, NanoCPUs: 500000000,
	}, "nginx:alpine")
	if err != nil {
		t.Fatal(err)
	}
	var req map[string]any
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatal(err)
	}
	host := req["HostConfig"].(map[string]any)
	if host["Memory"].(float64) != 268435456 || host["NanoCpus"].(float64) != 500000000 ||
		host["NetworkMode"] != "shop-net" {
		t.Fatalf("host config = %v", host)
	}
	endpoints := req["NetworkingConfig"].(map[string]any)["EndpointsConfig"].(map[string]any)
	if _, ok := endpoints["shop-net"]; !ok {
		t.Fatalf("endpoints = %v", endpoints)
	}
	// No limits: the fields are absent, not zero.
	body, err = containerCreateBody(ContainerSpec{Name: "web", Image: "nginx:alpine"}, "nginx:alpine")
	if err != nil {
		t.Fatal(err)
	}
	req = map[string]any{}
	_ = json.Unmarshal(body, &req)
	host = req["HostConfig"].(map[string]any)
	if _, ok := host["Memory"]; ok {
		t.Fatalf("zero memory was sent: %v", host)
	}
	if _, ok := host["NanoCpus"]; ok {
		t.Fatalf("zero nano cpus was sent: %v", host)
	}
	if _, ok := req["NetworkingConfig"]; ok {
		t.Fatalf("empty network sent NetworkingConfig")
	}
}

func TestCreateRefusesMissingNetworkBeforeCreate(t *testing.T) {
	createHit := false
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.45/networks":
			_, _ = io.WriteString(w, `[{"Id":"n1","Name":"bridge","Driver":"bridge"}]`)
		case "/v1.45/containers/create":
			createHit = true
			_, _ = io.WriteString(w, `{"Id":"c1"}`)
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	})
	_, err := client.CreateUserContainer(context.Background(), protocol.DockerCreateSpec{
		Image: "nginx:alpine", Network: "gone",
	}, nil, "")
	if CodeOf(err) != protocol.CodeDockerNetworkNotFound {
		t.Fatalf("err = %v", err)
	}
	if createHit {
		t.Fatal("missing network must not reach create")
	}
}

func TestCreateNetworkExistenceAcceptsBridgeDriver(t *testing.T) {
	var sent map[string]any
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.45/networks":
			_, _ = io.WriteString(w, `[{"Id":"n1","Name":"shop-net","Driver":"bridge"}]`)
		case "/v1.45/containers/create":
			dec := json.NewDecoder(r.Body)
			_ = dec.Decode(&sent)
			_, _ = io.WriteString(w, `{"Id":"c1"}`)
		case "/v1.45/containers/c1/start":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	})
	out, err := client.CreateUserContainer(context.Background(), protocol.DockerCreateSpec{
		Image: "nginx:alpine", Network: "shop-net", MemoryBytes: 6 << 20, NanoCPUs: 10_000_000,
	}, nil, "")
	if err != nil || out.Name != "sp-container" && out.ID != "c1" {
		t.Fatalf("create = %+v err=%v", out, err)
	}
	if sent["HostConfig"].(map[string]any)["NetworkMode"] != "shop-net" {
		t.Fatalf("body = %v", sent)
	}
}

func TestInspectProjectsLimits(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{
			"Id":"c1","Name":"/web","Created":"2026-12-01T00:00:00Z",
			"Config":{"Image":"nginx:alpine"},
			"State":{"Status":"running"},
			"HostConfig":{"Memory":268435456,"NanoCpus":500000000}
		}`)
	})
	detail, err := client.InspectContainer(context.Background(), "c1")
	if err != nil {
		t.Fatal(err)
	}
	if detail.MemoryLimit != 268435456 || detail.NanoCPUs != 500000000 {
		t.Fatalf("detail = %+v", detail)
	}
}

// TestCreateMissingImageKeepsDaemonReason covers the one 404 /containers/create
// returns: the daemon reports a missing image there, never a missing container,
// and its sentence is the only thing that tells the operator which reference
// was wrong.
func TestCreateMissingImageKeepsDaemonReason(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"message":"No such image: nginx:typo"}`)
	})
	_, err := client.CreateContainer(context.Background(), ContainerSpec{
		Name: "web", Image: "nginx:typo",
	})
	if CodeOf(err) != protocol.CodeDockerImageNotFound {
		t.Fatalf("code = %q err = %v", CodeOf(err), err)
	}
	if !strings.Contains(err.Error(), "No such image: nginx:typo") {
		t.Fatalf("the daemon's reason was dropped: %v", err)
	}
}

// TestCreateMissingNetworkIsNetworkNotFound is the other 404 create can return.
func TestCreateMissingNetworkIsNetworkNotFound(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"message":"network shop-net not found"}`)
	})
	_, err := client.CreateContainer(context.Background(), ContainerSpec{
		Name: "web", Image: "nginx:1.27", Network: "shop-net",
	})
	if CodeOf(err) != protocol.CodeDockerNetworkNotFound {
		t.Fatalf("code = %q err = %v", CodeOf(err), err)
	}
}

// TestCreateBodyPublishesContainerOnlyPort pins the third spelling the create
// form documents ("80", "80/udp"): an empty host port asks the daemon to pick
// one, which only happens when the binding is sent with an empty HostPort.
func TestCreateBodyPublishesContainerOnlyPort(t *testing.T) {
	body, err := containerCreateBody(ContainerSpec{
		Name: "web", Image: "nginx:alpine",
		Ports: []PortBinding{{ContainerPort: 80, Protocol: "udp"}},
	}, "nginx:alpine")
	if err != nil {
		t.Fatal(err)
	}
	var req map[string]any
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatal(err)
	}
	host := req["HostConfig"].(map[string]any)
	bindings, ok := host["PortBindings"].(map[string]any)["80/udp"].([]any)
	if !ok || len(bindings) != 1 {
		t.Fatalf("80/udp is exposed but never published: %s", body)
	}
	if bindings[0].(map[string]any)["HostPort"] != "" {
		t.Fatalf("an empty host port must stay empty: %s", body)
	}
}
