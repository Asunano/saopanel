package docker

import (
	"net/http"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func TestDockerAsyncPullRoutes(t *testing.T) {
	agent := &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		switch req.Action {
		case protocol.DockerActionPullStart:
			return protocol.DockerPullProgress{
				Reference: req.Reference, Running: true,
				Phase: protocol.DockerPullPhaseDownloading, Percent: 12.5,
			}, nil
		case protocol.DockerActionPullStatus:
			return protocol.DockerPullProgress{
				Reference: "alpine:3.20", Done: true, Percent: 100,
				Phase: protocol.DockerPullPhaseDone,
			}, nil
		case protocol.DockerActionPullCancel:
			return protocol.DockerPullProgress{Reference: "alpine:3.20", Canceled: true}, nil
		default:
			return nil, nil
		}
	}}
	m := enabledModule(agent, "web")

	rec := serveDocker(t, m, dockerRequest(http.MethodPost, "/images/pull/async",
		`{"reference":"alpine:3.20"}`, true))
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"running":true`) {
		t.Fatalf("async pull = %d %s", rec.Code, rec.Body.String())
	}
	if agent.last().Action != protocol.DockerActionPullStart ||
		agent.last().Reference != "alpine:3.20" {
		t.Fatalf("request = %+v", agent.last())
	}

	rec = serveDocker(t, m, dockerRequest(http.MethodGet, "/images/pull/status", "", true))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"done":true`) {
		t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
	}

	rec = serveDocker(t, m, dockerRequest(http.MethodPost, "/images/pull/cancel", "", true))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"canceled":true`) {
		t.Fatalf("cancel = %d %s", rec.Code, rec.Body.String())
	}
}

func TestDockerAsyncPullValidation(t *testing.T) {
	m := enabledModule(&fakeDockerAgent{}, "web")
	rec := serveDocker(t, m, dockerRequest(http.MethodPost, "/images/pull/async",
		`{"reference":""}`, true))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty reference = %d %s", rec.Code, rec.Body.String())
	}
	rec = serveDocker(t, m, dockerRequest(http.MethodPost, "/images/pull/async",
		`{"reference":"alpine:3.20","nope":1}`, true))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown field = %d %s", rec.Code, rec.Body.String())
	}

	disabled := New(Deps{})
	disabled.SetAgent(&fakeDockerAgent{})
	rec = serveDocker(t, disabled, dockerRequest(http.MethodGet, "/images/pull/status", "", true))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("disabled status = %d %s", rec.Code, rec.Body.String())
	}
}
