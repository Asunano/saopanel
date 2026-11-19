package jobs

import "testing"

// TestAppInstallSpecNeedsItsPaths: the child reads the panel's paths from the
// spec, so a submission without them must fail at submit time, not halfway
// through an install.
func TestAppInstallSpecNeedsItsPaths(t *testing.T) {
	good := Spec{Kind: KindAppInstall, Target: "nginx",
		AppsRoot: "/var/lib/saopanel/apps", UnitDir: "/etc/systemd/system", ManifestDir: "/usr/share/saopanel/apps"}
	if err := good.Validate(); err != nil {
		t.Fatalf("valid spec rejected: %v", err)
	}
	cases := map[string]Spec{
		"no target":   {Kind: KindAppInstall, AppsRoot: "/a", UnitDir: "/u", ManifestDir: "/m"},
		"path target": {Kind: KindAppInstall, Target: "../etc", AppsRoot: "/a", UnitDir: "/u", ManifestDir: "/m"},
		"no apps":     {Kind: KindAppInstall, Target: "nginx", UnitDir: "/u", ManifestDir: "/m"},
		"no unitdir":  {Kind: KindAppInstall, Target: "nginx", AppsRoot: "/a", ManifestDir: "/m"},
		"no manifest": {Kind: KindAppInstall, Target: "nginx", AppsRoot: "/a", UnitDir: "/u"},
	}
	for name, spec := range cases {
		if err := spec.Validate(); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}
