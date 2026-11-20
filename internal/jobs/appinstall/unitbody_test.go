package appinstall

import (
	"strings"
	"testing"
)

// TestUnitRunsAsTheServiceAccount: the unit must not run nginx as root, must
// grant exactly the one capability it needs to bind 80, and must not use a
// PIDFile (the managed config keeps nginx in the foreground).
func TestUnitRunsAsTheServiceAccount(t *testing.T) {
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	app := appFor(h, tarball(t, "ok"), "https://example.invalid/a.tar.gz")
	body := h.inst.unitBody(app)

	for _, want := range []string{
		"Type=simple\n",
		"User=" + h.inst.serviceUser + "\n",
		"Group=" + h.inst.serviceUser + "\n",
		"AmbientCapabilities=CAP_NET_BIND_SERVICE\n",
		"CapabilityBoundingSet=CAP_NET_BIND_SERVICE\n",
		"ExecStart=" + h.inst.Current("nginx") + "/sbin/nginx -c " + h.inst.Current("nginx") + "/conf/nginx.conf -p " + h.inst.Current("nginx") + "\n",
		"WantedBy=multi-user.target\n",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("unit is missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "PIDFile") {
		t.Fatalf("unit still pins a PIDFile:\n%s", body)
	}
	if strings.Contains(body, "Type=forking") {
		t.Fatalf("unit still forks:\n%s", body)
	}
	// Every path in an Exec line has to be absolute: the unit does not inherit
	// the installer's working directory.
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "Exec") && strings.Contains(line, " .") {
			t.Fatalf("relative argument in %q", line)
		}
	}
}
