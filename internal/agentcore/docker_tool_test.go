package agentcore

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

type dockerTestError struct{ code string }

func (e *dockerTestError) Error() string { return "docker test failure" }
func (e *dockerTestError) Code() string  { return e.code }

type fakeDockerManager struct {
	calls int
	req   protocol.DockerManageRequest
	data  any
	err   error
}

func (f *fakeDockerManager) Do(_ context.Context, req protocol.DockerManageRequest) (any, error) {
	f.calls++
	f.req = req
	return f.data, f.err
}

func TestDockerToolNameIsFixed(t *testing.T) {
	a := &Agent{}
	for _, name := range []string{"docker.exec", "docker.manage ", "container.ps"} {
		if _, ok := a.execDockerTool(context.Background(), "1", &protocol.ToolCall{Tool: name}); ok {
			t.Fatalf("docker tool accepted %q", name)
		}
	}
}

func TestDockerToolStrictDecodeAndUnknownAction(t *testing.T) {
	mgr := &fakeDockerManager{}
	for _, body := range []string{
		`{"action":"ps","argv":["rm","-rf"]}`,
		`{"action":"ps"} {"action":"rm"}`,
		`not-json`,
	} {
		frame, ok := execDockerToolWith(context.Background(), "1", &protocol.ToolCall{
			Tool: protocol.DockerTool, Args: []byte(body),
		}, mgr)
		if !ok || frame.ToolResult == nil || frame.ToolResult.Code != "args_invalid" {
			t.Fatalf("%s = %+v ok=%v", body, frame, ok)
		}
	}
	if mgr.calls != 0 {
		t.Fatalf("invalid request reached manager: %d", mgr.calls)
	}
	frame, ok := execDockerToolWith(context.Background(), "1", &protocol.ToolCall{
		Tool: protocol.DockerTool, Args: []byte(`{"action":"exec"}`),
	}, mgr)
	if !ok || frame.ToolResult == nil || frame.ToolResult.Code != protocol.CodeDockerUnsupported {
		t.Fatalf("unknown action = %+v ok=%v", frame, ok)
	}
	if mgr.calls != 0 {
		t.Fatalf("unknown action reached manager: %d", mgr.calls)
	}
}

func TestDockerToolDispatchAndDefaults(t *testing.T) {
	cases := []struct {
		body   string
		action string
		id     string
		tail   int
	}{
		{`{"action":"ps","all":true}`, protocol.DockerActionPS, "", 0},
		{`{"action":"inspect","id":"web-1"}`, protocol.DockerActionInspect, "web-1", 0},
		{`{"action":"logs","id":"web-1"}`, protocol.DockerActionLogs, "web-1", 200},
		{`{"action":"stats","id":"web-1"}`, protocol.DockerActionStats, "web-1", 0},
		{`{"action":"images"}`, protocol.DockerActionImages, "", 0},
		{`{"action":"networks"}`, protocol.DockerActionNetworks, "", 0},
		{`{"action":"compose"}`, protocol.DockerActionCompose, "", 0},
		{`{"action":"rename","id":"web-1","name":"web-2"}`, protocol.DockerActionRename, "web-1", 0},
	}
	for _, tc := range cases {
		mgr := &fakeDockerManager{data: map[string]any{"ok": true}}
		frame, ok := execDockerToolWith(context.Background(), "1", &protocol.ToolCall{
			Tool: protocol.DockerTool, Args: []byte(tc.body),
		}, mgr)
		if !ok || frame.ToolResult == nil || !frame.ToolResult.OK {
			t.Fatalf("%s = %+v ok=%v", tc.body, frame, ok)
		}
		if mgr.calls != 1 || mgr.req.Action != tc.action || mgr.req.ID != tc.id {
			t.Fatalf("%s reached manager as %+v", tc.body, mgr.req)
		}
		if tc.action == protocol.DockerActionLogs && mgr.req.Tail != tc.tail {
			t.Fatalf("tail = %d, want %d", mgr.req.Tail, tc.tail)
		}
	}
}

func TestDockerToolErrorMapping(t *testing.T) {
	mgr := &fakeDockerManager{err: &dockerTestError{code: protocol.CodeDockerConfirmInvalid}}
	frame, _ := execDockerToolWith(context.Background(), "1", &protocol.ToolCall{
		Tool: protocol.DockerTool, Args: []byte(`{"action":"rm","id":"web","confirm":"wrong"}`),
	}, mgr)
	if frame.ToolResult == nil || frame.ToolResult.OK ||
		frame.ToolResult.Code != protocol.CodeDockerConfirmInvalid {
		t.Fatalf("error mapping = %+v", frame.ToolResult)
	}
}

func newDockerTestServer(t *testing.T, handle func(http.ResponseWriter, *http.Request)) *dockerctl.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			_, _ = io.WriteString(w, `{"Version":"27.0.0","ApiVersion":"1.45"}`)
			return
		}
		handle(w, r)
	}))
	t.Cleanup(srv.Close)
	return dockerctl.NewClient(dockerctl.Options{BaseURL: srv.URL, HTTPClient: srv.Client()})
}

func TestAgentDockerRemoveConfirmIsCheckedAgain(t *testing.T) {
	deletes := 0
	client := newDockerTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1.45/containers/web/json":
			_, _ = io.WriteString(w, `{"Id":"abc","Name":"/web","State":{"Status":"running"}}`)
		case r.Method == http.MethodDelete:
			deletes++
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s", r.URL.RequestURI())
		}
	})
	mgr := &agentDocker{client: client, now: time.Now, stats: map[string]dockerStatsCache{}}
	_, err := mgr.Do(context.Background(), protocol.DockerManageRequest{
		Action: protocol.DockerActionRemove, ID: "web", Confirm: "other",
	})
	if dockerctl.CodeOf(err) != protocol.CodeDockerConfirmInvalid || deletes != 0 {
		t.Fatalf("remove = %v deletes=%d", err, deletes)
	}
	out, err := mgr.Do(context.Background(), protocol.DockerManageRequest{
		Action: protocol.DockerActionRemove, ID: "web", Confirm: "web",
	})
	if err != nil || deletes != 1 {
		t.Fatalf("remove = %+v err=%v deletes=%d", out, err, deletes)
	}
}

func TestAgentDockerStatsCache(t *testing.T) {
	var hits atomic.Int32
	client := newDockerTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1.45/containers/web/stats" {
			t.Errorf("unexpected request %s", r.URL.RequestURI())
		}
		hits.Add(1)
		_, _ = io.WriteString(w, `{
			"id":"abc","cpu_stats":{"cpu_usage":{"total_usage":200},"system_cpu_usage":2000,"online_cpus":1},
			"precpu_stats":{"cpu_usage":{"total_usage":100},"system_cpu_usage":1000}
		}`)
	})
	now := time.Unix(1_700_000_000, 0)
	mgr := &agentDocker{client: client, now: func() time.Time { return now }, stats: map[string]dockerStatsCache{}}
	req := protocol.DockerManageRequest{Action: protocol.DockerActionStats, ID: "web"}
	if _, err := mgr.Do(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Do(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("stats requests = %d, want cached single call", hits.Load())
	}
	now = now.Add(61 * time.Second)
	if _, err := mgr.Do(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 2 {
		t.Fatalf("stats requests after TTL = %d", hits.Load())
	}
}

func TestAgentDockerComposeDispatchNeverRemoves(t *testing.T) {
	client := newDockerTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1.45/containers/json":
			_, _ = io.WriteString(w, `[{"Id":"a","Names":["demo/web-1"],"State":"exited","Labels":{"com.docker.compose.project":"demo","com.docker.compose.service":"web"}}]`)
		case r.URL.Path == "/v1.45/containers/a/start":
			w.WriteHeader(http.StatusNoContent)
		default:
			if strings.HasPrefix(r.Method, "DELETE") {
				t.Errorf("compose removed a container: %s", r.URL.RequestURI())
			}
			t.Errorf("unexpected request %s", r.URL.RequestURI())
		}
	})
	mgr := &agentDocker{client: client, now: time.Now, stats: map[string]dockerStatsCache{}}
	data, err := mgr.Do(context.Background(), protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeUp, Project: "demo", Confirm: "demo",
	})
	if err != nil {
		t.Fatal(err)
	}
	result, ok := data.(protocol.DockerComposeResult)
	if !ok || len(result.Started) != 1 {
		raw, _ := json.Marshal(data)
		t.Fatalf("compose result = %s", raw)
	}
}

func TestDockerToolCreateRequiresSpec(t *testing.T) {
	mgr := &fakeDockerManager{data: protocol.DockerCreateResult{}}
	frame, ok := execDockerToolWith(context.Background(), "1", &protocol.ToolCall{
		Tool: protocol.DockerTool, Args: []byte(`{"action":"create"}`),
	}, mgr)
	if !ok || frame.ToolResult == nil || frame.ToolResult.Code != protocol.CodeDockerRequestInvalid {
		t.Fatalf("create without spec = %+v ok=%v", frame, ok)
	}
	if mgr.calls != 0 {
		t.Fatalf("invalid create reached manager: %d", mgr.calls)
	}
}
