package agentcore

import (
	"net/http"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

// TestAPIDockerPruneRoutes pins the four bulk-cleanup routes: POST only, the
// fixed prune confirmation, the matching approval tool, and the all switch that
// only the volume route accepts.
func TestAPIDockerPruneRoutes(t *testing.T) {
	cases := []struct {
		name, path, action, tool string
		query                    string
		wantAll                  bool
	}{
		{"containers", apiPathContainersPrune, protocol.DockerActionPruneContainers,
			apiToolDockerContainerPrune, "confirm=prune", false},
		{"volumes", apiPathVolumesPrune, protocol.DockerActionPruneVolumes,
			apiToolDockerVolumePrune, "confirm=prune&all=1", true},
		{"networks", apiPathNetworksPrune, protocol.DockerActionPruneNetworks,
			apiToolDockerNetworkPrune, "confirm=prune", false},
		{"build cache", apiPathBuildCachePrune, protocol.DockerActionPruneBuildCache,
			apiToolDockerBuildPrune, "confirm=prune", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if writeToolMethod[tc.tool] != http.MethodPost {
				t.Fatalf("method = %q", writeToolMethod[tc.tool])
			}
			if toolRisk(tc.tool) != apiApprovalRiskDestructive {
				t.Fatalf("risk = %q", toolRisk(tc.tool))
			}
			mgr := &apiDockerManager{data: protocol.DockerPruneResult{
				Deleted: []string{"one"}, SpaceReclaimed: 7,
			}}
			s := newDockerHTTPTestServer(t, mgr)
			rec := apiWriteBody(t, s, http.MethodPost, tc.path+"?"+tc.query,
				apiTestToken, nil, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
			}
			call := dockerCall(t, mgr)
			if call.Action != tc.action || call.Confirm != "PRUNE" || call.All != tc.wantAll {
				t.Fatalf("call = %+v, want action %q all=%v", call, tc.action, tc.wantAll)
			}
			if out := dataAs[protocol.DockerPruneResult](t, envelopeOf(t, rec)); out.SpaceReclaimed != 7 {
				t.Fatalf("payload = %+v", out)
			}
		})
	}
}

// TestAPIDockerPruneConfirmAndMethod keeps the destructive gate ahead of the
// backend and refuses every non-POST shape.
func TestAPIDockerPruneConfirmAndMethod(t *testing.T) {
	for _, path := range []string{
		apiPathContainersPrune, apiPathVolumesPrune, apiPathNetworksPrune, apiPathBuildCachePrune,
	} {
		mgr := &apiDockerManager{}
		s := newDockerHTTPTestServer(t, mgr)
		rec := apiWriteBody(t, s, http.MethodPost, path, apiTestToken, nil, nil)
		if rec.Code != http.StatusUnprocessableEntity ||
			!strings.Contains(rec.Body.String(), "confirm_required") {
			t.Fatalf("%s missing confirm = %d %s", path, rec.Code, rec.Body)
		}
		rec = apiWriteBody(t, s, http.MethodPost, path+"?confirm=clean", apiTestToken, nil, nil)
		if rec.Code != http.StatusUnprocessableEntity ||
			!strings.Contains(rec.Body.String(), "confirm_mismatch") {
			t.Fatalf("%s wrong confirm = %d %s", path, rec.Code, rec.Body)
		}
		rec = apiDo(t, s, http.MethodGet, path+"?confirm=prune", apiTestToken, "")
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s GET = %d, want 405", path, rec.Code)
		}
		if len(mgr.calls) != 0 {
			t.Fatalf("%s reached the backend with %+v", path, mgr.calls)
		}
	}
}

// TestAPIDockerCreateGeneratesBlankName is audit D11 on the agent half: a v1
// create with no name must reach the daemon with the generated name the page
// promised, not a 422.
func TestAPIDockerCreateGeneratesBlankName(t *testing.T) {
	mgr := &apiDockerManager{data: protocol.DockerCreateResult{
		ID: "id", Name: "generated", Image: "nginx:alpine", Started: true,
	}}
	s := newDockerHTTPTestServer(t, mgr)
	body := jsonBytes(t, protocol.DockerCreateSpec{Image: "nginx:alpine"})
	rec := apiWriteBody(t, s, http.MethodPost, apiPathContainers, apiTestToken, body, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	call := dockerCall(t, mgr)
	if call.Spec == nil || len(call.Spec.Name) != len("sp-")+12 ||
		call.Spec.Name[:3] != "sp-" {
		t.Fatalf("spec name = %+v", call.Spec)
	}
}

// TestAPIDockerObjectListPaging is audit D17 on the backend half: the three
// object lists accept the same q/limit/offset vocabulary as containers.
func TestAPIDockerObjectListPaging(t *testing.T) {
	cases := []struct {
		path   string
		action string
	}{
		{apiPathImages, protocol.DockerActionImages},
		{apiPathNetworks, protocol.DockerActionNetworks},
		{apiPathVolumes, protocol.DockerActionVolumes},
	}
	for _, tc := range cases {
		mgr := &apiDockerManager{data: map[string]any{}}
		s := newDockerHTTPTestServer(t, mgr)
		rec := apiGet(t, s, tc.path+"?query=web&limit=2&offset=1", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d", tc.path, rec.Code)
		}
		call := dockerCall(t, mgr)
		if call.Action != tc.action || call.Query != "web" || call.Limit != 2 || call.Offset != 1 {
			t.Fatalf("%s call = %+v", tc.path, call)
		}
	}
	// A non-integer limit is 422 before the daemon.
	mgr := &apiDockerManager{}
	s := newDockerHTTPTestServer(t, mgr)
	wantAPIError(t, apiGet(t, s, apiPathImages+"?limit=x", nil),
		http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
}

// TestAPIDockerHostUninstallKeepDataDefault is audit D18: an omitted keep_data
// is nil on the wire (the backend then keeps the data), and an explicit false
// survives as false.
func TestAPIDockerHostUninstallKeepDataDefault(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want *bool
	}{
		{"omitted", `{"confirm":"UNINSTALL DOCKER"}`, nil},
		{"true", `{"confirm":"UNINSTALL DOCKER","keep_data":true}`, &boolTrue},
		{"false", `{"confirm":"UNINSTALL DOCKER","keep_data":false}`, &boolFalse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr := &apiDockerManager{data: protocol.DockerUninstallResult{}}
			s := newDockerHTTPTestServer(t, mgr)
			rec := apiWriteBody(t, s, http.MethodPost, apiPathDockerHostUninstall,
				apiTestToken, []byte(tc.body), nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
			}
			call := dockerCall(t, mgr)
			switch {
			case tc.want == nil:
				if call.KeepData != nil {
					t.Fatalf("keep_data = %v, want omitted", *call.KeepData)
				}
			case call.KeepData == nil || *call.KeepData != *tc.want:
				t.Fatalf("keep_data = %v, want %v", call.KeepData, *tc.want)
			}
			if got := dockerUninstallKeepData(call.KeepData); got != (tc.name != "false") {
				t.Fatalf("effective keep = %v for %s", got, tc.name)
			}
		})
	}
}

var (
	boolTrue  = true
	boolFalse = false
)
