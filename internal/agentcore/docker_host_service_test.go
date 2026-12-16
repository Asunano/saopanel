package agentcore

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/approvaltoken"
	"saopanel/pkg/protocol"
)

// serviceInstaller builds an installer whose fake init system answers the
// unit-state queries. service and socket are the two systemd units' states;
// the tests flip them the way the real init system would.
func serviceInstaller(init string, service, socket *bool) *dockerInstaller {
	d := newDockerInstaller("/run/saopanel-service-test.sock")
	d.euid = func() int { return 0 }
	d.serviceWait = 20 * time.Millisecond
	paths := map[string]string{"docker": "/usr/bin/docker"}
	switch init {
	case "systemd":
		paths["systemctl"] = "/usr/bin/systemctl"
	case "openrc":
		paths["rc-service"] = "/sbin/rc-service"
	}
	d.runner = &fakeDockerHostRunner{paths: paths, fails: map[string]bool{}, outputs: map[string]string{
		"systemctl start docker":       "started",
		"systemctl stop docker":        "stopped",
		"systemctl restart docker":     "restarted",
		"systemctl stop docker.socket": "",
		"rc-service docker start":      "started",
		"docker --version":             "Docker version 29.1.0, build x",
	}}
	setUnit(d.runner.(*fakeDockerHostRunner), "docker", service)
	if init == "systemd" {
		setUnit(d.runner.(*fakeDockerHostRunner), "docker.socket", socket)
	}
	return d
}

// setUnit makes one systemd unit answer `is-active` the way active says. The
// real command exits 0 only while the unit is active.
func setUnit(runner *fakeDockerHostRunner, unit string, active *bool) {
	key := "systemctl is-active " + unit
	if active != nil && *active {
		runner.outputs[key] = "active"
		delete(runner.fails, key)
		return
	}
	runner.outputs[key] = "inactive"
	runner.fails[key] = true
}

func boolPtr(v bool) *bool { return &v }

// serviceTransitionRunner applies a unit transition after one fixed command,
// the way the real init system changes the unit state.
type serviceTransitionRunner struct {
	inner *fakeDockerHostRunner
	cmd   string
	after func()
}

func (r serviceTransitionRunner) LookPath(name string) (string, error) { return r.inner.LookPath(name) }

func (r serviceTransitionRunner) Run(ctx context.Context, env []string, name string,
	args ...string) ([]byte, []byte, error) {
	out, errOut, err := r.inner.Run(ctx, env, name, args...)
	if err == nil && strings.Join(append([]string{filepath.Base(name)}, args...), " ") == r.cmd {
		r.after()
	}
	return out, errOut, err
}

func TestDockerServiceArgv(t *testing.T) {
	cases := []struct {
		init, verb, want string
	}{
		{"systemd", "start", "systemctl start docker"},
		{"systemd", "stop", "systemctl stop docker"},
		{"systemd", "restart", "systemctl restart docker"},
		{"openrc", "start", "rc-service docker start"},
		{"sysv", "restart", "service docker restart"},
	}
	for _, tc := range cases {
		argv, ok := dockerServiceArgv(tc.init, tc.verb)
		if !ok || strings.Join(argv, " ") != tc.want {
			t.Fatalf("%s %s = %v (ok=%v)", tc.init, tc.verb, argv, ok)
		}
	}
	if _, ok := dockerServiceArgv("none", "start"); ok {
		t.Fatal("unknown init must have no argv")
	}
}

// The unit state is read with the init system's own query, never by connecting
// to the Docker socket: a connect would start a socket-activated daemon.
func TestDockerServiceStatusArgv(t *testing.T) {
	cases := []struct{ init, want string }{
		{"systemd", "systemctl is-active docker"},
		{"openrc", "rc-service docker status"},
		{"sysv", "service docker status"},
	}
	for _, tc := range cases {
		argv, ok := dockerServiceStatusArgv(tc.init)
		if !ok || strings.Join(argv, " ") != tc.want {
			t.Fatalf("%s status = %v (ok=%v)", tc.init, argv, ok)
		}
	}
	if _, ok := dockerServiceStatusArgv("none"); ok {
		t.Fatal("unknown init must have no status query")
	}
}

func TestDockerServiceConfirmIsBoundToVerb(t *testing.T) {
	for _, verb := range []string{"start", "stop", "restart"} {
		other := "START DOCKER"
		if verb == "start" {
			other = "STOP DOCKER"
		}
		d := serviceInstaller("systemd", boolPtr(false), boolPtr(false))
		if _, err := d.Service(context.Background(), verb, other); dockerctl.CodeOf(err) != protocol.CodeDockerConfirmInvalid {
			t.Fatalf("%s with wrong phrase = %v", verb, err)
		}
		if calls := d.runner.(*fakeDockerHostRunner).calls; len(calls) != 0 {
			t.Fatalf("%s with wrong phrase ran %v", verb, calls)
		}
	}
}

func TestDockerServiceRequiresRoot(t *testing.T) {
	d := serviceInstaller("systemd", nil, nil)
	d.euid = func() int { return 1000 }
	_, err := d.Service(context.Background(), "start", dockerServiceStartConfirm)
	if dockerctl.CodeOf(err) != protocol.CodeDockerRootRequired {
		t.Fatalf("err = %v", err)
	}
}

func TestDockerServiceBusy(t *testing.T) {
	d := serviceInstaller("systemd", boolPtr(false), boolPtr(false))
	d.runs = true
	_, err := d.Service(context.Background(), "start", dockerServiceStartConfirm)
	if dockerctl.CodeOf(err) != protocol.CodeDockerConflict {
		t.Fatalf("err = %v", err)
	}
	if len(d.runner.(*fakeDockerHostRunner).calls) != 0 {
		t.Fatal("busy service ran the init system")
	}
}

func TestDockerServiceStartReportsUnit(t *testing.T) {
	d := serviceInstaller("systemd", boolPtr(false), boolPtr(false))
	base := d.runner.(*fakeDockerHostRunner)
	d.runner = serviceTransitionRunner{inner: base, cmd: "systemctl start docker", after: func() {
		setUnit(base, "docker", boolPtr(true))
	}}
	out, err := d.Service(context.Background(), "start", dockerServiceStartConfirm)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Running || !out.Verified || out.PreviousRunning || out.Output != "started" {
		t.Fatalf("result = %+v", out)
	}
}

func TestDockerServiceStartDoesNotHideUnchangedUnit(t *testing.T) {
	d := serviceInstaller("systemd", boolPtr(false), boolPtr(false))
	out, err := d.Service(context.Background(), "start", dockerServiceStartConfirm)
	if err != nil {
		t.Fatal(err)
	}
	if out.Running || out.Verified {
		t.Fatalf("result = %+v", out)
	}
}

// A stop has to take docker.socket down with the service: while the socket
// unit listens, the next connection starts the daemon again.
func TestDockerServiceStopStopsSocketUnit(t *testing.T) {
	d := serviceInstaller("systemd", boolPtr(true), boolPtr(true))
	base := d.runner.(*fakeDockerHostRunner)
	d.runner = serviceTransitionRunner{inner: base, cmd: "systemctl stop docker", after: func() {
		setUnit(base, "docker", boolPtr(false))
		setUnit(base, "docker.socket", boolPtr(false))
	}}
	out, err := d.Service(context.Background(), "stop", dockerServiceStopConfirm)
	if err != nil {
		t.Fatal(err)
	}
	if out.Running || !out.Verified || !out.PreviousRunning {
		t.Fatalf("result = %+v", out)
	}
	var stopped []string
	for _, call := range base.calls {
		if line := strings.Join(call, " "); strings.HasPrefix(line, "systemctl stop") {
			stopped = append(stopped, line)
		}
	}
	if len(stopped) != 2 || stopped[0] != "systemctl stop docker" ||
		stopped[1] != "systemctl stop docker.socket" {
		t.Fatalf("stop commands = %v", stopped)
	}
}

// A host without socket activation answers "not loaded"; that is not a failure.
func TestDockerServiceStopWithoutSocketUnit(t *testing.T) {
	d := serviceInstaller("systemd", boolPtr(true), nil)
	base := d.runner.(*fakeDockerHostRunner)
	base.outputs["systemctl stop docker.socket"] = "Failed to stop docker.socket: Unit docker.socket not loaded."
	base.fails["systemctl stop docker.socket"] = true
	d.runner = serviceTransitionRunner{inner: base, cmd: "systemctl stop docker", after: func() {
		setUnit(base, "docker", boolPtr(false))
	}}
	out, err := d.Service(context.Background(), "stop", dockerServiceStopConfirm)
	if err != nil {
		t.Fatalf("a missing socket unit must not fail the stop: %v", err)
	}
	if out.Running || !out.Verified {
		t.Fatalf("result = %+v", out)
	}
}

// A socket unit that keeps listening after the stop is reported, not hidden.
func TestDockerServiceStopReportsListeningSocket(t *testing.T) {
	d := serviceInstaller("systemd", boolPtr(true), boolPtr(true))
	base := d.runner.(*fakeDockerHostRunner)
	d.runner = serviceTransitionRunner{inner: base, cmd: "systemctl stop docker", after: func() {
		setUnit(base, "docker", boolPtr(false))
	}}
	out, err := d.Service(context.Background(), "stop", dockerServiceStopConfirm)
	if err != nil {
		t.Fatal(err)
	}
	if out.Running || out.Verified {
		t.Fatalf("a listening socket unit must not verify: %+v", out)
	}
}

func TestDockerServiceStopFailsWhenSocketUnitRefuses(t *testing.T) {
	d := serviceInstaller("systemd", boolPtr(true), boolPtr(true))
	base := d.runner.(*fakeDockerHostRunner)
	base.outputs["systemctl stop docker.socket"] = "Failed to stop docker.socket: Access denied"
	base.fails["systemctl stop docker.socket"] = true
	d.runner = serviceTransitionRunner{inner: base, cmd: "systemctl stop docker", after: func() {
		setUnit(base, "docker", boolPtr(false))
	}}
	out, err := d.Service(context.Background(), "stop", dockerServiceStopConfirm)
	if err == nil || !strings.Contains(err.Error(), "docker.socket") {
		t.Fatalf("err = %v", err)
	}
	if out.Running {
		t.Fatalf("result = %+v", out)
	}
}

// Every command the lifecycle runs is an init-system call: nothing connects to
// the Docker socket.
func TestDockerServiceNeverDialsTheSocket(t *testing.T) {
	d := serviceInstaller("systemd", boolPtr(true), boolPtr(true))
	base := d.runner.(*fakeDockerHostRunner)
	d.runner = serviceTransitionRunner{inner: base, cmd: "systemctl stop docker", after: func() {
		setUnit(base, "docker", boolPtr(false))
		setUnit(base, "docker.socket", boolPtr(false))
	}}
	if _, err := d.Service(context.Background(), "stop", dockerServiceStopConfirm); err != nil {
		t.Fatal(err)
	}
	if d.probe != nil {
		t.Fatal("the test must exercise the init-system query, not the seam")
	}
	for _, call := range base.calls {
		if call[0] != "systemctl" {
			t.Fatalf("unexpected command: %v", call)
		}
	}
}

func TestDockerServiceOpenRCArgv(t *testing.T) {
	d := serviceInstaller("openrc", boolPtr(false), nil)
	base := d.runner.(*fakeDockerHostRunner)
	base.outputs["rc-service docker status"] = "stopped"
	base.fails["rc-service docker status"] = true
	d.runner = serviceTransitionRunner{inner: base, cmd: "rc-service docker start", after: func() {
		base.outputs["rc-service docker status"] = "started"
		delete(base.fails, "rc-service docker status")
	}}
	out, err := d.Service(context.Background(), "start", dockerServiceStartConfirm)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Running || !out.Verified {
		t.Fatalf("result = %+v", out)
	}
	if got := strings.Join(base.calls[0], " "); got != "rc-service docker status" {
		t.Fatalf("first command = %q", got)
	}
	if got := strings.Join(base.calls[1], " "); got != "rc-service docker start" {
		t.Fatalf("second command = %q", got)
	}
}

func TestDockerServiceNoneInitIsUnsupported(t *testing.T) {
	d := serviceInstaller("none", nil, nil)
	_, err := d.Service(context.Background(), "start", dockerServiceStartConfirm)
	if dockerctl.CodeOf(err) != protocol.CodeDockerUnsupported {
		t.Fatalf("err = %v", err)
	}
}

func TestDockerServiceStatusReportsCapability(t *testing.T) {
	d := serviceInstaller("systemd", nil, nil)
	d.euid = func() int { return 0 }
	status := d.Status(context.Background())
	if !status.ServiceManaged || !status.CanControl || status.ServiceName != "docker" {
		t.Fatalf("status = %+v", status)
	}
	if status.ServiceState != "stopped" {
		t.Fatalf("state = %q", status.ServiceState)
	}
}

func TestAPIDockerHostServiceRoute(t *testing.T) {
	if writeToolMethod[apiToolDockerHostService] != http.MethodPost {
		t.Fatalf("service method = %q", writeToolMethod[apiToolDockerHostService])
	}
	if toolRisk(apiToolDockerHostService) != apiApprovalRiskDestructive {
		t.Fatalf("service risk = %q", toolRisk(apiToolDockerHostService))
	}
	fx := newApprovalFixture(t)
	mgr := &apiDockerManager{data: protocol.DockerServiceResult{
		Action: "start", Service: "docker", Running: true, Verified: true,
	}}
	fx.s.docker = mgr
	body := jsonBytes(t, map[string]any{"service_action": "start", "confirm": dockerServiceStartConfirm})
	token := fx.mint(t, apiToolDockerHostService, http.MethodPost, apiPathDockerHostService, body,
		func(c *approvaltoken.Claims) { c.Risk = apiApprovalRiskDestructive })
	rec := fx.do(t, http.MethodPost, apiPathDockerHostService, body, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	call := dockerCall(t, mgr)
	if call.Action != protocol.DockerActionHostService || call.ServiceAction != "start" ||
		call.Confirm != dockerServiceStartConfirm {
		t.Fatalf("call = %+v", call)
	}
	out := dataAs[protocol.DockerServiceResult](t, envelopeOf(t, rec))
	if !out.Running || !out.Verified {
		t.Fatalf("payload = %+v", out)
	}
}

func TestAPIDockerHostServiceConfirmMismatch(t *testing.T) {
	fx := newApprovalFixture(t)
	mgr := &apiDockerManager{data: protocol.DockerServiceResult{}}
	fx.s.docker = mgr
	cases := []string{
		`{"service_action":"stop","confirm":"START DOCKER"}`,
		`{"service_action":"start","confirm":"start docker"}`,
		`{"service_action":"start"}`,
		`{"service_action":"enable","confirm":"START DOCKER"}`,
	}
	for _, raw := range cases {
		body := []byte(raw)
		token := fx.mint(t, apiToolDockerHostService, http.MethodPost, apiPathDockerHostService, body,
			func(c *approvaltoken.Claims) { c.Risk = apiApprovalRiskDestructive })
		wantAPIError(t, fx.do(t, http.MethodPost, apiPathDockerHostService, body, token),
			http.StatusUnprocessableEntity, "args_invalid")
	}
	if len(mgr.calls) != 0 {
		t.Fatalf("confirm failures reached backend: %+v", mgr.calls)
	}
	if n := fx.consumedCount(t); n != 0 {
		t.Fatalf("confirm failures consumed %d token(s)", n)
	}
}

func TestAPIDockerHostServiceMethod(t *testing.T) {
	s := newDockerHTTPTestServer(t, &apiDockerManager{})
	rec := apiDo(t, s, http.MethodPut, apiPathDockerHostService, apiTestToken, "")
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("status = %d, allow = %q", rec.Code, rec.Header().Get("Allow"))
	}
}
