package agentcore

// P4a tag route tests: POST /v1/images/tag takes {source,target}, runs
// docker.image (write) through the approval gate, and answers 200 with
// DockerImageTagResult. The fake backend records the normalised request, so the
// test proves the HTTP layer never talks to Docker for an invalid reference.

import (
	"net/http"
	"testing"

	"saopanel/pkg/protocol"
)

func TestAPIDockerImageTag(t *testing.T) {
	mgr := &dockerObjectManager{data: protocol.DockerImageTagResult{
		Source: "nginx:1.25", Target: "registry.example.com/team/app:1.0", ID: "sha256:1",
	}}
	s := newDockerObjectServer(t, mgr)
	body := jsonBytes(t, map[string]string{
		"source": "nginx:1.25",
		"target": "registry.example.com/team/app:1.0",
	})
	rec := apiWriteBody(t, s, http.MethodPost, apiPathImages+"/tag", apiTestToken, body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	call := objectCall(t, mgr)
	if call.Action != protocol.DockerActionImageTag ||
		call.ID != "nginx:1.25" ||
		call.Reference != "registry.example.com/team/app:1.0" {
		t.Fatalf("request = %+v", call)
	}
	out := dataAs[protocol.DockerImageTagResult](t, envelopeOf(t, rec))
	if out.Source != "nginx:1.25" || out.Target != "registry.example.com/team/app:1.0" ||
		out.ID != "sha256:1" {
		t.Fatalf("payload = %+v", out)
	}
}

func TestAPIDockerImageTagInvalid(t *testing.T) {
	mgr := &dockerObjectManager{}
	s := newDockerObjectServer(t, mgr)
	cases := []struct {
		name string
		body []byte
		code string
	}{
		{"empty body", nil, protocol.CodeDockerImageInvalid},
		{"empty source", []byte(`{"source":"","target":"app:1.0"}`), protocol.CodeDockerImageInvalid},
		{"empty target", []byte(`{"source":"nginx:1.25","target":""}`), protocol.CodeDockerImageInvalid},
		{"bad source", []byte(`{"source":"../evil","target":"app:1.0"}`), protocol.CodeDockerImageInvalid},
		{"bad target", []byte(`{"source":"nginx:1.25","target":"../evil"}`), protocol.CodeDockerImageInvalid},
		{"unknown field", []byte(`{"source":"nginx:1.25","target":"app:1.0","force":true}`),
			protocol.CodeDockerRequestInvalid},
		{"broken json", []byte(`{`), protocol.CodeDockerRequestInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mgr.calls = nil
			wantAPIError(t, apiWriteBody(t, s, http.MethodPost, apiPathImages+"/tag",
				apiTestToken, tc.body, nil), http.StatusUnprocessableEntity, tc.code)
			if len(mgr.calls) != 0 {
				t.Fatalf("backend reached with %+v", mgr.calls)
			}
		})
	}
}

func TestAPIDockerImageTagRouting(t *testing.T) {
	s := newDockerObjectServer(t, &dockerObjectManager{})
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		rec := apiDo(t, s, method, apiPathImages+"/tag", apiTestToken, "")
		if rec.Code != http.StatusMethodNotAllowed ||
			rec.Header().Get("Allow") != http.MethodPost {
			t.Fatalf("%s tag: status = %d, Allow = %q",
				method, rec.Code, rec.Header().Get("Allow"))
		}
	}
	// Authentication runs before routing: no token is 401, not 405.
	wantAPIError(t, apiDo(t, s, http.MethodPost, apiPathImages+"/tag", "", ""),
		http.StatusUnauthorized, "unauthenticated")
}

func TestAPIDockerImageTagApproval(t *testing.T) {
	if toolRisk(apiToolDockerImage) != apiApprovalRiskWrite {
		t.Fatal("docker.image must be write")
	}
	if writeToolMethod[apiToolDockerImage] != http.MethodPost {
		t.Fatalf("docker.image method = %q, want POST", writeToolMethod[apiToolDockerImage])
	}

	fx := newApprovalFixture(t)
	mgr := &dockerObjectManager{data: protocol.DockerImageTagResult{
		Source: "nginx:1.25", Target: "app:1.0", ID: "sha256:1",
	}}
	fx.s.docker = mgr
	body := jsonBytes(t, map[string]string{"source": "nginx:1.25", "target": "app:1.0"})
	target := apiPathImages + "/tag"

	token := fx.mint(t, apiToolDockerImage, http.MethodPost, target, body, nil)
	if rec := fx.do(t, http.MethodPost, target, body, token); rec.Code != http.StatusOK {
		t.Fatalf("approved tag: status = %d (%s)", rec.Code, rec.Body)
	}
	if call := objectCall(t, mgr); call.Action != protocol.DockerActionImageTag ||
		call.ID != "nginx:1.25" || call.Reference != "app:1.0" {
		t.Fatalf("approved tag request = %+v", call)
	}

	// Missing, wrong-risk and wrong-body tokens never reach the daemon.
	mgr.calls = nil
	wantAPIError(t, fx.do(t, http.MethodPost, target, body, ""),
		http.StatusForbidden, codeApprovalRequired)
	wrongBody := jsonBytes(t, map[string]string{"source": "nginx:1.25", "target": "app:2.0"})
	otherToken := fx.mint(t, apiToolDockerImage, http.MethodPost, target, wrongBody, nil)
	wantAPIError(t, fx.do(t, http.MethodPost, target, body, otherToken),
		http.StatusForbidden, codeApprovalArgsMismatch)
	if len(mgr.calls) != 0 {
		t.Fatalf("backend reached by a rejected approval: %+v", mgr.calls)
	}
	if n := fx.consumedCount(t); n != 1 {
		t.Fatalf("consumed rows = %d, want the approved tag only", n)
	}
}
