package agentcore

// P4a-7c route tests: the fake dockerManager proves what the HTTP layer passes
// on, while routing, the single-segment project rule, the down confirm and the
// YAML bound are decided in this file. The real-token approval tests live in
// api_docker_compose_approval_test.go.

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func composeJSONHeaders() map[string]string {
	return map[string]string{"Content-Type": "application/json"}
}

// composeChunkedWrite sends a body the transport did not declare a length for,
// so ServeHTTP's 1 MiB request check cannot decide and the handler's own bounds
// are what the test observes.
func composeChunkedWrite(t *testing.T, s *APIServer, method, path string,
	body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.ContentLength = -1
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestAPIComposeList(t *testing.T) {
	mgr := &apiDockerManager{data: protocol.DockerComposeList{
		Projects: []protocol.DockerComposeProject{
			{Name: "shop", PanelManaged: true, Services: []string{"web"},
				WorkingDir: "/srv/halo", StorageSource: "custom",
				DefaultDir: "/opt/saopanel/docker/compose/shop",
				Warnings:   []string{"服务 web: privileged（容器获得接近宿主 root 的权限）"}},
		},
		Count: 1,
	}}
	s := newDockerHTTPTestServer(t, mgr)
	rec := apiGet(t, s, apiPathCompose, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.Action != protocol.DockerActionCompose || call.Project != "" {
		t.Fatalf("request = %+v", call)
	}
	out := dataAs[protocol.DockerComposeList](t, envelopeOf(t, rec))
	if out.Count != 1 || len(out.Projects) != 1 || out.Projects[0].Name != "shop" ||
		!out.Projects[0].PanelManaged || out.Projects[0].StorageSource != "custom" ||
		out.Projects[0].DefaultDir != "/opt/saopanel/docker/compose/shop" ||
		len(out.Projects[0].Warnings) != 1 ||
		out.Projects[0].Warnings[0] != "服务 web: privileged（容器获得接近宿主 root 的权限）" {
		t.Fatalf("list payload = %+v", out)
	}
	if !strings.Contains(rec.Body.String(), `"warnings"`) {
		t.Fatalf("list warnings missing from the wire: %s", rec.Body)
	}
}

func TestAPIComposeFileAndLogs(t *testing.T) {
	mgr := &apiDockerManager{data: protocol.DockerComposeFile{
		Project: "shop", Path: "/root/compose/shop/compose.yaml",
		Content: "services:\n  web:\n    image: nginx\n", Size: 31,
		Services: []string{"web"},
	}}
	s := newDockerHTTPTestServer(t, mgr)

	rec := apiGet(t, s, apiPathCompose+"/shop/file", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("file status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.Action != protocol.DockerActionComposeFile ||
		call.Project != "shop" {
		t.Fatalf("file request = %+v", call)
	}
	out := dataAs[protocol.DockerComposeFile](t, envelopeOf(t, rec))
	if out.Project != "shop" || out.Size != 31 || len(out.Services) != 1 {
		t.Fatalf("file payload = %+v", out)
	}

	mgr.calls = nil
	mgr.data = protocol.DockerComposeLogs{Project: "shop", Logs: "web up\n", Bytes: 7}
	rec = apiGet(t, s, apiPathCompose+"/shop/logs", url.Values{"tail": {"50"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("logs status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.Action != protocol.DockerActionComposeLogs ||
		call.Project != "shop" || call.Tail != 50 {
		t.Fatalf("logs request = %+v", call)
	}
	if out := dataAs[protocol.DockerComposeLogs](t, envelopeOf(t, rec)); out.Logs != "web up\n" {
		t.Fatalf("logs payload = %+v", out)
	}

	// tail is dockerctl's bound; an invalid one never reaches the manager.
	for _, bad := range []string{"0", "5001", "abc", "-3"} {
		mgr.calls = nil
		wantAPIError(t, apiGet(t, s, apiPathCompose+"/shop/logs", url.Values{"tail": {bad}}),
			http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
		if len(mgr.calls) != 0 {
			t.Fatalf("tail=%q reached the manager", bad)
		}
	}
	// An absent tail keeps dockerctl's default (200).
	mgr.calls = nil
	if rec := apiGet(t, s, apiPathCompose+"/shop/logs", nil); rec.Code != http.StatusOK {
		t.Fatalf("default tail status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.Tail != 200 {
		t.Fatalf("default tail = %d, want 200", call.Tail)
	}
}

func TestAPIComposeSaveAndApply(t *testing.T) {
	mgr := &apiDockerManager{data: protocol.DockerComposeSaveResult{
		Project: "shop", Path: "/root/compose/shop/compose.yaml",
		Bytes: 31, Services: []string{"web"},
	}}
	s := newDockerHTTPTestServer(t, mgr)

	const yaml = "services:\n  web:\n    image: nginx:alpine\n"
	rec := apiWriteBody(t, s, http.MethodPut, apiPathCompose+"/shop", apiTestToken,
		jsonBytes(t, map[string]any{"yaml": yaml, "project_dir": "/srv/shop", "pull": true}),
		composeJSONHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("save status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.Action != protocol.DockerActionComposeSave ||
		call.Project != "shop" || call.YAML != yaml ||
		call.ProjectDir != "/srv/shop" || !call.Pull {
		t.Fatalf("save request = %+v", call)
	}
	if out := dataAs[protocol.DockerComposeSaveResult](t, envelopeOf(t, rec)); out.Project != "shop" {
		t.Fatalf("save payload = %+v", out)
	}

	mgr.calls = nil
	mgr.data = protocol.DockerComposeSaveResult{Project: "shop", Output: "Started"}
	rec = apiWriteBody(t, s, http.MethodPost, apiPathCompose+"/shop/apply", apiTestToken, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("apply status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.Action != protocol.DockerActionComposeApply ||
		call.Project != "shop" || call.YAML != "" {
		t.Fatalf("apply request = %+v", call)
	}
	// apply starts the stored file: a body carrying a new file is refused, not
	// silently written.
	mgr.calls = nil
	wantAPIError(t, apiWriteBody(t, s, http.MethodPost, apiPathCompose+"/shop/apply",
		apiTestToken, jsonBytes(t, map[string]string{"yaml": yaml}), composeJSONHeaders()),
		http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	if len(mgr.calls) != 0 {
		t.Fatalf("apply with a body reached the manager: %+v", mgr.calls)
	}

	// An empty save is the backend's malformed-compose case, not a 400.
	mgr.calls = nil
	wantAPIError(t, apiWriteBody(t, s, http.MethodPut, apiPathCompose+"/shop",
		apiTestToken, nil, nil),
		http.StatusUnprocessableEntity, protocol.CodeDockerComposeInvalid)
	wantAPIError(t, apiWriteBody(t, s, http.MethodPut, apiPathCompose+"/shop",
		apiTestToken, jsonBytes(t, map[string]string{"yaml": yaml, "start": "yes"}),
		composeJSONHeaders()),
		http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	if len(mgr.calls) != 0 {
		t.Fatalf("invalid saves reached the manager: %+v", mgr.calls)
	}
}

func TestAPIComposeUp(t *testing.T) {
	mgr := &apiDockerManager{data: protocol.DockerComposeResult{
		Project: "shop", Action: protocol.DockerActionComposeUp, Started: []string{"web"},
	}}
	s := newDockerHTTPTestServer(t, mgr)

	rec := apiWriteBody(t, s, http.MethodPost, apiPathCompose+"/shop/up?confirm=shop",
		apiTestToken, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("up status = %d (%s)", rec.Code, rec.Body)
	}
	call := dockerCall(t, mgr)
	if call.Action != protocol.DockerActionComposeUp || call.Project != "shop" ||
		call.Confirm != "shop" || call.RemoveVolumes {
		t.Fatalf("up request = %+v", call)
	}
	out := dataAs[protocol.DockerComposeResult](t, envelopeOf(t, rec))
	if len(out.Started) != 1 || out.Started[0] != "web" {
		t.Fatalf("up payload = %+v", out)
	}
}

func TestAPIComposeDown(t *testing.T) {
	mgr := &apiDockerManager{data: protocol.DockerComposeResult{
		Project: "shop", Action: protocol.DockerActionComposeDown, Stopped: []string{"web"},
	}}
	s := newDockerHTTPTestServer(t, mgr)

	// down stops the running members: it is compose.down, never compose.remove,
	// so the stored file and the volumes survive.
	rec := apiWriteBody(t, s, http.MethodPost, apiPathCompose+"/shop/down?confirm=shop",
		apiTestToken, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("down status = %d (%s)", rec.Code, rec.Body)
	}
	call := dockerCall(t, mgr)
	if call.Action != protocol.DockerActionComposeDown || call.Project != "shop" ||
		call.Confirm != "shop" || call.RemoveVolumes {
		t.Fatalf("down request = %+v", call)
	}
	out := dataAs[protocol.DockerComposeResult](t, envelopeOf(t, rec))
	if len(out.Stopped) != 1 || out.Stopped[0] != "web" {
		t.Fatalf("down payload = %+v", out)
	}
}

func TestAPIComposeActionConfirmAndBody(t *testing.T) {
	mgr := &apiDockerManager{}
	s := newDockerHTTPTestServer(t, mgr)

	// A missing or wrong confirm is a malformed request (§4.7), not a protocol
	// failure, and it never reaches the manager. Both verbs take it from the
	// query, because that is what the approval hash and the gate cover.
	for _, path := range []string{
		apiPathCompose + "/shop/up", apiPathCompose + "/shop/up?confirm=",
		apiPathCompose + "/shop/up?confirm=other",
		apiPathCompose + "/shop/down", apiPathCompose + "/shop/down?confirm=",
		apiPathCompose + "/shop/down?confirm=other",
	} {
		env := wantAPIError(t, apiWriteBody(t, s, http.MethodPost, path, apiTestToken, nil, nil),
			http.StatusUnprocessableEntity, codeArgsInvalid)
		if field, _ := env.Details["field"].(string); field != "confirm" {
			t.Fatalf("%s details = %+v, want field confirm", path, env.Details)
		}
	}
	if len(mgr.calls) != 0 {
		t.Fatalf("unconfirmed compose actions reached the manager: %+v", mgr.calls)
	}

	// A body is not the confirmation carrier and is refused rather than
	// silently ignored. In particular the old {"confirm","remove_volumes"}
	// removal body can no longer be mistaken for a stop.
	for _, path := range []string{
		apiPathCompose + "/shop/up?confirm=shop",
		apiPathCompose + "/shop/down?confirm=shop",
	} {
		wantAPIError(t, apiWriteBody(t, s, http.MethodPost, path, apiTestToken,
			jsonBytes(t, map[string]any{"confirm": "shop", "remove_volumes": true}),
			composeJSONHeaders()),
			http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	}
	if len(mgr.calls) != 0 {
		t.Fatalf("compose bodies reached the manager: %+v", mgr.calls)
	}
}

func TestAPIComposeMethodNotAllowed(t *testing.T) {
	s := newDockerHTTPTestServer(t, &apiDockerManager{})
	cases := []struct{ method, path, allow string }{
		{http.MethodPost, apiPathCompose, http.MethodGet},
		{http.MethodDelete, apiPathCompose, http.MethodGet},
		{http.MethodGet, apiPathCompose + "/shop", "PUT, DELETE"},
		{http.MethodPatch, apiPathCompose + "/shop", "PUT, DELETE"},
		{http.MethodDelete, apiPathCompose + "/shop/file", http.MethodGet},
		{http.MethodGet, apiPathCompose + "/shop/apply", http.MethodPost},
		{http.MethodGet, apiPathCompose + "/shop/up", http.MethodPost},
		{http.MethodPut, apiPathCompose + "/shop/up", http.MethodPost},
		{http.MethodGet, apiPathCompose + "/shop/down", http.MethodPost},
		{http.MethodPut, apiPathCompose + "/shop/down", http.MethodPost},
	}
	for _, tc := range cases {
		rec := apiDo(t, s, tc.method, tc.path, apiTestToken, "")
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s: status = %d, want 405 (%s)", tc.method, tc.path, rec.Code, rec.Body)
		}
		if got := rec.Header().Get("Allow"); got != tc.allow {
			t.Fatalf("%s %s: Allow = %q, want %q", tc.method, tc.path, got, tc.allow)
		}
	}
}

func TestAPIComposeNotFoundPaths(t *testing.T) {
	s := newDockerHTTPTestServer(t, &apiDockerManager{})
	// Each path is claimed by /v1/compose and has no route: an empty project, a
	// dot segment, an unknown verb, a deeper path and a trailing slash.
	for _, p := range []string{
		apiPathCompose + "//file",
		apiPathCompose + "/./file",
		apiPathCompose + "/../file",
		apiPathCompose + "/shop/unknown",
		apiPathCompose + "/shop/file/x",
		apiPathCompose + "/shop/up/x",
		apiPathCompose + "/shop/",
	} {
		wantAPIError(t, apiGet(t, s, p, nil), http.StatusNotFound, "not_found")
	}
	// A project name outside dockerctl's grammar is the backend's 422, not a
	// route: the shape is a single segment, so the request reaches the normalizer.
	mgr := s.docker.(*apiDockerManager)
	wantAPIError(t, apiGet(t, s, apiPathCompose+"/sh@op/file", nil),
		http.StatusUnprocessableEntity, protocol.CodeDockerComposeInvalid)
	if len(mgr.calls) != 0 {
		t.Fatalf("an invalid project name reached the manager: %+v", mgr.calls)
	}
}

func TestAPIComposeAuthAndUnavailable(t *testing.T) {
	s := newDockerHTTPTestServer(t, &apiDockerManager{})
	// Authentication precedes routing, so an unauthenticated caller cannot tell
	// a compose route from an unknown path.
	wantAPIError(t, apiDo(t, s, http.MethodGet, apiPathCompose, "", ""),
		http.StatusUnauthorized, "unauthenticated")
	wantAPIError(t, apiWriteBody(t, s, http.MethodPut, apiPathCompose+"/shop",
		"", []byte(`{"yaml":"services: {}"}`), composeJSONHeaders()),
		http.StatusUnauthorized, "unauthenticated")

	// No manager: every compose route answers 503 instead of reaching a handler
	// or an approval failure.
	down := newDockerHTTPTestServer(t, nil)
	for _, rec := range []*httptest.ResponseRecorder{
		apiGet(t, down, apiPathCompose, nil),
		apiGet(t, down, apiPathCompose+"/shop/file", nil),
		apiGet(t, down, apiPathCompose+"/shop/logs", nil),
		apiWriteBody(t, down, http.MethodPut, apiPathCompose+"/shop", apiTestToken,
			jsonBytes(t, map[string]string{"yaml": "services: {}"}), composeJSONHeaders()),
		apiWriteBody(t, down, http.MethodPost, apiPathCompose+"/shop/apply", apiTestToken, nil, nil),
		apiWriteBody(t, down, http.MethodPost, apiPathCompose+"/shop/up?confirm=shop",
			apiTestToken, nil, nil),
		apiWriteBody(t, down, http.MethodPost, apiPathCompose+"/shop/down?confirm=shop",
			apiTestToken, nil, nil),
		apiDo(t, down, http.MethodDelete, apiPathCompose+"/shop?confirm=shop", apiTestToken, ""),
	} {
		wantAPIError(t, rec, http.StatusServiceUnavailable, protocol.CodeDockerUnavailable)
	}
}

func TestAPIComposeYAMLBound(t *testing.T) {
	mgr := &apiDockerManager{}
	s := newDockerHTTPTestServer(t, mgr)

	// One byte over the surface's bound is 413 before any backend sees it.
	over := jsonBytes(t, map[string]string{"yaml": strings.Repeat("a", composeYAMLMaxBytes+1)})
	wantAPIError(t, composeChunkedWrite(t, s, http.MethodPut, apiPathCompose+"/shop", over),
		http.StatusRequestEntityTooLarge, "payload_too_large")
	if len(mgr.calls) != 0 {
		t.Fatalf("an oversized compose file reached the manager: %+v", mgr.calls)
	}

	// Exactly at the surface's bound passes this layer and is refused by
	// dockerctl's smaller storage bound (128 KiB, dockerctl.MaxComposeFile), which
	// is the one that decides whether a document can be written.
	atLimit := jsonBytes(t, map[string]string{"yaml": strings.Repeat("a", composeYAMLMaxBytes)})
	wantAPIError(t, composeChunkedWrite(t, s, http.MethodPut, apiPathCompose+"/shop", atLimit),
		http.StatusUnprocessableEntity, protocol.CodeDockerComposeInvalid)
	if len(mgr.calls) != 0 {
		t.Fatalf("an unstorable compose file reached the manager: %+v", mgr.calls)
	}
}

func TestAPIComposeStorage(t *testing.T) {
	want := protocol.DockerComposeStorage{
		DockerRoot: "/opt/saopanel/docker", DataRoot: "/opt/saopanel/docker/data",
		ComposeRoot: "/opt/saopanel/docker/compose",
		BindsRoot:   "/opt/saopanel/docker/binds",
		BackupsRoot: "/opt/saopanel/docker/backups/compose",
	}
	mgr := &apiDockerManager{data: want}
	s := newDockerHTTPTestServer(t, mgr)
	rec := apiGet(t, s, apiPathComposeStorage, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("storage = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.Action != protocol.DockerActionComposeStorage ||
		call.Project != "" {
		t.Fatalf("storage request = %+v", call)
	}
	out := dataAs[protocol.DockerComposeStorage](t, envelopeOf(t, rec))
	if out != want {
		t.Fatalf("storage payload = %+v", out)
	}
}
