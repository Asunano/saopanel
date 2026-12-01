package appinstall

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

type fakeContainer struct {
	ID     string
	Name   string
	Image  string
	State  string
	Labels map[string]string
}

type fakeEngine struct {
	t        *testing.T
	mu       sync.Mutex
	nextID   int
	rows     map[string]*fakeContainer
	pulls    int
	creates  []map[string]any
	failNext string
}

func newFakeEngine(t *testing.T) (*fakeEngine, *dockerctl.Client) {
	t.Helper()
	e := &fakeEngine{t: t, rows: map[string]*fakeContainer{}}
	srv := httptest.NewServer(http.HandlerFunc(e.serve))
	t.Cleanup(srv.Close)
	return e, dockerctl.NewClient(dockerctl.Options{BaseURL: srv.URL, HTTPClient: srv.Client()})
}

func (e *fakeEngine) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/version" {
		_, _ = io.WriteString(w, `{"Version":"27.0.0","ApiVersion":"1.45"}`)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/v1.45")
	switch {
	case path == "/images/create":
		e.mu.Lock()
		e.pulls++
		e.mu.Unlock()
		_, _ = io.WriteString(w, `{"status":"Downloaded newer image"}`+"\n")
	case path == "/containers/json":
		e.list(w)
	case path == "/containers/create":
		e.create(w, r)
	case strings.HasSuffix(path, "/start"):
		e.lifecycle(w, path, "running")
	case strings.HasSuffix(path, "/stop"):
		e.lifecycle(w, path, "exited")
	case strings.HasSuffix(path, "/json"):
		e.inspect(w, path)
	case strings.HasSuffix(path, "/rename"):
		e.rename(w, r, path)
	case r.Method == http.MethodDelete && strings.HasPrefix(path, "/containers/"):
		e.remove(w, path)
	default:
		e.t.Fatalf("fake engine: unexpected %s %s", r.Method, r.URL.RequestURI())
	}
}

func (e *fakeEngine) list(w http.ResponseWriter) {
	e.mu.Lock()
	defer e.mu.Unlock()
	rows := make([]map[string]any, 0, len(e.rows))
	for _, row := range e.rows {
		rows = append(rows, map[string]any{
			"Id": row.ID, "Names": []string{"/" + row.Name}, "Image": row.Image,
			"State": row.State, "Labels": row.Labels,
		})
	}
	_ = json.NewEncoder(w).Encode(rows)
}

func (e *fakeEngine) create(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		e.t.Fatal(err)
	}
	name := r.URL.Query().Get("name")
	e.mu.Lock()
	defer e.mu.Unlock()
	e.nextID++
	id := fmt.Sprintf("ctr-%d", e.nextID)
	labels := map[string]string{}
	if raw, ok := body["Labels"].(map[string]any); ok {
		for key, value := range raw {
			labels[key] = fmt.Sprint(value)
		}
	}
	e.rows[id] = &fakeContainer{
		ID: id, Name: name, Image: fmt.Sprint(body["Image"]), State: "created", Labels: labels,
	}
	e.creates = append(e.creates, body)
	_, _ = fmt.Fprintf(w, `{"Id":%q}`, id)
}

func (e *fakeEngine) lifecycle(w http.ResponseWriter, path, state string) {
	id := strings.TrimSuffix(strings.TrimPrefix(path, "/containers/"), "/"+map[string]string{
		"running": "start", "exited": "stop",
	}[state])
	e.mu.Lock()
	row := e.rows[id]
	fail := row != nil && e.failNext != "" && strings.Contains(row.Name, e.failNext)
	if fail {
		e.failNext = ""
	}
	if row != nil && !fail {
		row.State = state
	}
	e.mu.Unlock()
	if fail {
		http.Error(w, "start refused", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (e *fakeEngine) inspect(w http.ResponseWriter, path string) {
	id := strings.TrimSuffix(strings.TrimPrefix(path, "/containers/"), "/json")
	e.mu.Lock()
	row := e.rows[id]
	if row == nil {
		for _, candidate := range e.rows {
			if candidate.Name == id {
				row = candidate
				break
			}
		}
	}
	if row == nil {
		e.mu.Unlock()
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	snapshot := *row
	e.mu.Unlock()
	labels, _ := json.Marshal(snapshot.Labels)
	running := snapshot.State == "running"
	_, _ = fmt.Fprintf(w, `{"Id":%q,"Name":%q,"Created":"2026-01-01T00:00:00Z",`+
		`"Image":"sha256:img","State":{"Status":%q,"Running":%t,"ExitCode":0,`+
		`"Health":{"Status":"healthy"}},"Config":{"Image":%q,"Labels":%s},`+
		`"HostConfig":{"RestartPolicy":{"Name":"unless-stopped"}},`+
		`"NetworkSettings":{"Networks":{}},"Mounts":[]}`,
		snapshot.ID, "/"+snapshot.Name, snapshot.State, running, snapshot.Image, labels)
}

func (e *fakeEngine) rename(w http.ResponseWriter, r *http.Request, path string) {
	id := strings.TrimSuffix(strings.TrimPrefix(path, "/containers/"), "/rename")
	name := r.URL.Query().Get("name")
	e.mu.Lock()
	if row := e.rows[id]; row != nil {
		row.Name = name
	}
	e.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (e *fakeEngine) remove(w http.ResponseWriter, path string) {
	id := strings.TrimPrefix(path, "/containers/")
	e.mu.Lock()
	delete(e.rows, id)
	e.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (e *fakeEngine) state(name string) *fakeContainer {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, row := range e.rows {
		if row.Name == name {
			copy := *row
			return &copy
		}
	}
	return nil
}

func dockerTestApp(version string) manifest.Manifest {
	return manifest.Manifest{
		ID: "demo", Name: "Demo", Version: version, Build: "sao-r1",
		Runtime: manifest.Runtime{Kind: "docker"},
		Docker: &manifest.DockerSpec{
			Image: "registry.example.com/demo:" + version,
			Ports: []string{"18080:80"}, Volumes: []string{"{data}/www:/app"},
			Env: map[string]string{"TZ": "UTC"},
			Healthcheck: &manifest.DockerHealth{
				Cmd: []string{"CMD", "true"}, IntervalSec: 1, TimeoutSec: 1,
				Retries: 2, StartPeriodSec: 1,
			},
		},
		Uninstall: manifest.Uninstall{Keep: []string{manifest.DataPlaceholder}},
	}
}

func newDockerInstaller(t *testing.T, engine *fakeEngine, client *dockerctl.Client) (*Installer, string) {
	t.Helper()
	root := t.TempDir()
	inst, err := New(Options{
		AppsRoot: filepath.Join(root, "apps"), UnitDir: filepath.Join(root, "units"),
		Env: &fakeEnv{}, DockerClient: client,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return inst, root
}

func TestInstallDockerCreatesManagedContainerAndKeepsData(t *testing.T) {
	engine, client := newFakeEngine(t)
	inst, root := newDockerInstaller(t, engine, client)
	app := dockerTestApp("1.0.0")
	if err := inst.Install(context.Background(), app, nil); err != nil {
		t.Fatal(err)
	}
	final := engine.state("saopanel-demo")
	if final == nil || final.State != "running" {
		t.Fatalf("final container = %+v", final)
	}
	if final.Labels[protocol.DockerLabelManaged] != "true" ||
		final.Labels[protocol.DockerLabelApp] != "demo" {
		t.Fatalf("labels = %+v", final.Labels)
	}
	hostData := filepath.Join(root, "data", "demo", "www")
	if fi, err := os.Stat(hostData); err != nil || !fi.IsDir() {
		t.Fatalf("data dir = %v err=%v", fi, err)
	}
	if engine.pulls != 1 || len(engine.creates) != 1 {
		t.Fatalf("pulls=%d creates=%d", engine.pulls, len(engine.creates))
	}
	if err := inst.Uninstall(context.Background(), app, nil); err != nil {
		t.Fatal(err)
	}
	if engine.state("saopanel-demo") != nil {
		t.Fatal("container survived uninstall")
	}
	if _, err := os.Stat(hostData); err != nil {
		t.Fatalf("data directory was removed: %v", err)
	}
}

func TestUpgradeDockerReplacesOnlyAfterCandidateHealthy(t *testing.T) {
	engine, client := newFakeEngine(t)
	inst, _ := newDockerInstaller(t, engine, client)
	old := dockerTestApp("1.0.0")
	if err := inst.Install(context.Background(), old, nil); err != nil {
		t.Fatal(err)
	}
	next := dockerTestApp("2.0.0")
	if err := inst.Install(context.Background(), next, nil); err != nil {
		t.Fatal(err)
	}
	final := engine.state("saopanel-demo")
	if final == nil || final.Image != "registry.example.com/demo:2.0.0" {
		t.Fatalf("final = %+v", final)
	}
	if engine.state("saopanel-demo-sao-old") != nil ||
		engine.state("saopanel-demo-sao-next") != nil {
		t.Fatalf("upgrade left auxiliary containers: %+v", engine.rows)
	}
}

func TestFailedDockerUpgradeKeepsOldContainerRunning(t *testing.T) {
	engine, client := newFakeEngine(t)
	inst, _ := newDockerInstaller(t, engine, client)
	if err := inst.Install(context.Background(), dockerTestApp("1.0.0"), nil); err != nil {
		t.Fatal(err)
	}
	engine.failNext = "saopanel-demo-sao-next"
	err := inst.Install(context.Background(), dockerTestApp("2.0.0"), nil)
	if err == nil {
		t.Fatal("failed start was reported as success")
	}
	final := engine.state("saopanel-demo")
	if final == nil || final.State != "running" ||
		final.Image != "registry.example.com/demo:1.0.0" {
		t.Fatalf("old container was not restored: %+v", final)
	}
	if engine.state("saopanel-demo-sao-next") != nil {
		t.Fatal("failed candidate was not removed")
	}
}

func TestCleanupDockerRemovesOnlyCandidate(t *testing.T) {
	engine, client := newFakeEngine(t)
	inst, _ := newDockerInstaller(t, engine, client)
	app := dockerTestApp("1.0.0")
	if err := inst.Install(context.Background(), app, nil); err != nil {
		t.Fatal(err)
	}
	engine.mu.Lock()
	engine.rows["candidate"] = &fakeContainer{
		ID: "candidate", Name: "saopanel-demo-sao-next", State: "created",
		Labels: map[string]string{protocol.DockerLabelManaged: "true", protocol.DockerLabelApp: "demo"},
	}
	engine.mu.Unlock()
	inst.Cleanup(context.Background(), app)
	if engine.state("saopanel-demo-sao-next") != nil {
		t.Fatal("candidate was not cleaned")
	}
	if engine.state("saopanel-demo") == nil {
		t.Fatal("cleanup removed the installed container")
	}
}

func TestDockerInstallFailsClearlyWhenDaemonUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "daemon down", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	client := dockerctl.NewClient(dockerctl.Options{BaseURL: srv.URL, HTTPClient: srv.Client()})
	inst, _ := newDockerInstaller(t, nil, client)
	err := inst.Install(context.Background(), dockerTestApp("1.0.0"), nil)
	if err == nil {
		t.Fatal("unavailable daemon was reported as success")
	}
	code, _ := CodeOf(err)
	if code != protocol.CodeDockerUnavailable {
		t.Fatalf("code = %q err=%v", code, err)
	}
}
