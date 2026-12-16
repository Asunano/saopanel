package agentcore

// P4a-7d removal route tests: DELETE /v1/compose/{project} proves the method,
// the query parameters, the project confirm and the body refusal, while the
// real-token approval test lives in api_docker_compose_approval_test.go.

import (
	"net/http"
	"testing"

	"saopanel/pkg/protocol"
)

func TestAPIComposeRemove(t *testing.T) {
	if got := writeToolMethod[apiToolDockerComposeRemove]; got != http.MethodDelete {
		t.Fatalf("docker.compose.remove method = %q, want DELETE", got)
	}
	mgr := &apiDockerManager{data: protocol.DockerComposeRemoveResult{
		Project: "shop", Removed: true, RemovedVolumes: true, Output: "Stopped\nRemoved",
	}}
	s := newDockerHTTPTestServer(t, mgr)

	// The project travels in the path, the typed confirmation in the query and
	// the volume switch only when the operator asked for it.
	rec := apiDo(t, s, http.MethodDelete,
		apiPathCompose+"/shop?confirm=shop&remove_volumes=1", apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("remove status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.Action != protocol.DockerActionComposeRemove ||
		call.Project != "shop" || call.Confirm != "shop" || !call.RemoveVolumes {
		t.Fatalf("remove request = %+v", call)
	}
	if out := dataAs[protocol.DockerComposeRemoveResult](t, envelopeOf(t, rec)); !out.Removed ||
		!out.RemovedVolumes {
		t.Fatalf("remove payload = %+v", out)
	}

	// The default keeps the volumes: only an explicit switch asks for --volumes.
	mgr.calls = nil
	mgr.data = protocol.DockerComposeRemoveResult{Project: "shop", Removed: true}
	rec = apiDo(t, s, http.MethodDelete, apiPathCompose+"/shop?confirm=shop", apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("default remove status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.RemoveVolumes {
		t.Fatalf("default remove request = %+v", call)
	}

	// A body is not the parameter carrier: the old removal body is refused.
	mgr.calls = nil
	wantAPIError(t, apiWriteBody(t, s, http.MethodDelete,
		apiPathCompose+"/shop?confirm=shop&remove_volumes=1", apiTestToken,
		[]byte(`{"confirm":"shop","remove_volumes":true}`), composeJSONHeaders()),
		http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)

	// remove_volumes is a strict boolean; a word is 422, never a silent default.
	wantAPIError(t, apiDo(t, s, http.MethodDelete,
		apiPathCompose+"/shop?confirm=shop&remove_volumes=maybe", apiTestToken, ""),
		http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	if len(mgr.calls) != 0 {
		t.Fatalf("a refused removal reached the manager: %+v", mgr.calls)
	}
}

func TestAPIComposeRemoveConfirm(t *testing.T) {
	mgr := &apiDockerManager{}
	s := newDockerHTTPTestServer(t, mgr)

	// A missing or wrong confirm is the §4.7 malformed request and never reaches
	// the manager, exactly like down's.
	for _, path := range []string{
		apiPathCompose + "/shop",
		apiPathCompose + "/shop?confirm=",
		apiPathCompose + "/shop?confirm=other",
	} {
		env := wantAPIError(t, apiDo(t, s, http.MethodDelete, path, apiTestToken, ""),
			http.StatusUnprocessableEntity, codeArgsInvalid)
		if field, _ := env.Details["field"].(string); field != "confirm" {
			t.Fatalf("%s details = %+v, want field confirm", path, env.Details)
		}
	}
	// A project outside dockerctl's grammar is the backend's 422, not a route.
	wantAPIError(t, apiDo(t, s, http.MethodDelete,
		apiPathCompose+"/sh@op?confirm=sh@op", apiTestToken, ""),
		http.StatusUnprocessableEntity, protocol.CodeDockerComposeInvalid)
	if len(mgr.calls) != 0 {
		t.Fatalf("an unconfirmed or invalid removal reached the manager: %+v", mgr.calls)
	}
}
