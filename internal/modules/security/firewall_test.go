package security

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFirewallUFWEnabledFromConfig(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "usr", "sbin", "ufw"), "fixture")
	writeFixture(t, filepath.Join(root, "etc", "ufw", "ufw.conf"), "ENABLED=yes\n")

	got := detectFirewall(Deps{FirewallRoot: root})
	if !got.Available {
		t.Fatalf("unavailable: %+v", got)
	}
	ufw := backendByName(got.Backends, "ufw")
	if ufw == nil || !ufw.Installed || !ufw.Enabled || ufw.Active != "active" {
		t.Fatalf("ufw = %+v", ufw)
	}
	if got.Protection != "active" || got.ActiveBackend != "ufw" {
		t.Fatalf("protection = %+v", got)
	}
}

func TestFirewallEmptyHostIsInactive(t *testing.T) {
	got := detectFirewall(Deps{FirewallRoot: t.TempDir()})
	if !got.Available || got.Protection != "inactive" {
		t.Fatalf("status = %+v", got)
	}
	if got.Reason == "" {
		t.Fatal("an empty host must explain why nothing was detected")
	}
	for _, b := range got.Backends {
		if b.Installed || b.Enabled || b.Active != "inactive" {
			t.Fatalf("backend claimed state on an empty host: %+v", b)
		}
	}
}

func TestFirewallFirewalldRunningState(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "usr", "bin", "firewall-cmd"), "fixture")
	writeFixture(t, filepath.Join(root, "etc", "firewalld", "firewalld.conf"), "DefaultZone=public\n")
	if err := os.MkdirAll(filepath.Join(root, "run", "firewalld"), 0o755); err != nil {
		t.Fatal(err)
	}

	got := detectFirewall(Deps{FirewallRoot: root})
	fw := backendByName(got.Backends, "firewalld")
	if fw == nil || !fw.Installed || fw.Active != "active" {
		t.Fatalf("firewalld = %+v", fw)
	}
}

func TestFirewallUnreadableStateIsUnknownNotError(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "usr", "sbin", "ufw"), "fixture")
	got := detectFirewall(Deps{FirewallRoot: root})
	ufw := backendByName(got.Backends, "ufw")
	if ufw == nil || ufw.Active != "unknown" {
		t.Fatalf("ufw = %+v", ufw)
	}
	if got.Protection != "unknown" {
		t.Fatalf("protection = %q", got.Protection)
	}
}

func backendByName(backends []FirewallBackend, name string) *FirewallBackend {
	for i := range backends {
		if backends[i].Name == name {
			return &backends[i]
		}
	}
	return nil
}
