package docker

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

type fakeIssuer struct {
	container string
	shell     string
	err       error
}

func (f *fakeIssuer) MintContainerTicket(_ *http.Request, container, shell string) (string, time.Time, error) {
	f.container, f.shell = container, shell
	if f.err != nil {
		return "", time.Time{}, f.err
	}
	return "ticket-1", time.Now().Add(time.Minute), nil
}

// runningAgent echoes the requested reference as the container name, so an
// allowlist test can tell "web" from "other".
func runningAgent() *fakeDockerAgent {
	return &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		return protocol.DockerContainerDetail{DockerContainer: protocol.DockerContainer{
			ID: req.ID + "-id", Name: req.ID, State: "running",
		}}, nil
	}}
}

func TestDockerContainerTerminalNeedsIssuer(t *testing.T) {
	m := enabledModule(runningAgent(), "web")
	rec := serveDocker(t, m, dockerRequest(http.MethodPost, "/containers/web/terminal",
		`{"shell":"sh"}`, true))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no issuer = %d %s", rec.Code, rec.Body.String())
	}
}

func TestDockerContainerTerminalMintsTicket(t *testing.T) {
	agent := runningAgent()
	m := enabledModule(agent, "web")
	issuer := &fakeIssuer{}
	m.SetTerminal(issuer)

	rec := serveDocker(t, m, dockerRequest(http.MethodPost, "/containers/web/terminal",
		`{"shell":"bash"}`, true))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ticket":"ticket-1"`) {
		t.Fatalf("terminal = %d %s", rec.Code, rec.Body.String())
	}
	if issuer.container != "web" || issuer.shell != "bash" {
		t.Fatalf("issuer got %q/%q", issuer.container, issuer.shell)
	}

	rec = serveDocker(t, m, dockerRequest(http.MethodPost, "/containers/web/terminal",
		`{"shell":"powershell"}`, true))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad shell = %d %s", rec.Code, rec.Body.String())
	}

	rec = serveDocker(t, m, dockerRequest(http.MethodPost, "/containers/other/terminal",
		`{"shell":"sh"}`, true))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("outside allowlist = %d %s", rec.Code, rec.Body.String())
	}
}

func TestDockerContainerTerminalRequiresRunning(t *testing.T) {
	agent := &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		return protocol.DockerContainerDetail{DockerContainer: protocol.DockerContainer{
			ID: req.ID + "-id", Name: req.ID, State: "exited",
		}}, nil
	}}
	m := enabledModule(agent, "web")
	m.SetTerminal(&fakeIssuer{})
	rec := serveDocker(t, m, dockerRequest(http.MethodPost, "/containers/web/terminal",
		`{"shell":"sh"}`, true))
	if rec.Code != http.StatusConflict {
		t.Fatalf("stopped container = %d %s", rec.Code, rec.Body.String())
	}
}

// AuthorizeContainer is the terminal socket's re-check; it must apply the same
// allowedDetail rule the minting path used, including the disabled module.
func TestAuthorizeContainerFollowsAllowlist(t *testing.T) {
	m := enabledModule(runningAgent(), "web")
	if err := m.AuthorizeContainer(context.Background(), "web"); err != nil {
		t.Fatalf("allowlisted container = %v", err)
	}
	err := m.AuthorizeContainer(context.Background(), "other")
	if code := dockerctl.CodeOf(err); code != protocol.CodeDockerNotAllowed {
		t.Fatalf("outside allowlist = %v / %q", err, code)
	}
}

func TestAuthorizeContainerRefusesDisabledModule(t *testing.T) {
	m := New(Deps{})
	err := m.AuthorizeContainer(context.Background(), "web")
	if code := dockerctl.CodeOf(err); code != protocol.CodeDockerDisabled {
		t.Fatalf("disabled = %v / %q", err, code)
	}
}
