package appinstall

import (
	"strings"
	"testing"

	"saopanel/internal/appstore/manifest"
)

// TestOnlySaopanelUnitsAreWritable: the manifest names the unit, and a bad
// manifest must not be able to make this agent overwrite something that is not
// ours — nginx.service, ssh.service, or the panel's own unit.
func TestOnlySaopanelUnitsAreWritable(t *testing.T) {
	for _, name := range []string{"nginx", "nginx.service", "saopanel", "saopanel-", "saopanel-a/b",
		"saopanel-a.b", "saopanel-a b", "../saopanel-x", "nginx saopanel-x"} {
		if err := validUnitName(name); err == nil {
			t.Fatalf("%q was accepted as a unit name", name)
		}
	}
	for _, name := range []string{"saopanel-nginx", "saopanel-php", "saopanel-nginx-2"} {
		if err := validUnitName(name); err != nil {
			t.Fatalf("%q was rejected: %v", name, err)
		}
	}
}

// TestWriteUnitRefusesAForeignUnit: the check has to be in the writing path, not
// only in the manifest parser, because this is the function that can clobber a
// file in /etc/systemd/system.
func TestWriteUnitRefusesAForeignUnit(t *testing.T) {
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	bad := appFor(h, tarball(t, "ok"), "https://example.invalid/a.tar.gz")
	bad.Services = []manifest.Service{{Unit: "nginx", Ports: []int{80}}}
	err := h.inst.writeUnit(bad)
	if err == nil {
		t.Fatal("writeUnit accepted nginx.service")
	}
	if code, _ := CodeOf(err); code != CodeUnit {
		t.Fatalf("code = %q, want %q", code, CodeUnit)
	}
	entries, err := readDirNames(h.unit)
	if err != nil {
		t.Fatalf("read unit dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("a unit file was written anyway: %v", entries)
	}
	if strings.Contains(strings.Join(entries, ","), "nginx") {
		t.Fatal("nginx unit leaked")
	}
}
