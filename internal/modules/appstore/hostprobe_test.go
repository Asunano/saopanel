package appstore

// The host probe is what makes takeover work: a machine that runs nginx, PHP-FPM
// and MySQL from its own packages satisfies an app's requirements without
// installing anything from the store.

import (
	"context"
	"testing"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/appstore/state"
)

func TestPHPSocketCapabilityNamesTheVersion(t *testing.T) {
	cases := map[string]string{
		"/run/php/php8.3-fpm.sock":     "php83_fpm",
		"/run/php/php8.2-fpm.sock":     "php82_fpm",
		"/run/php/php7.4-fpm.sock":     "php74_fpm",
		"/var/run/php/php8.3-fpm.sock": "php83_fpm",
	}
	for path, want := range cases {
		got, ok := phpSocketCapability(path)
		if !ok || got != want {
			t.Fatalf("%s -> %q, %v; want %q", path, got, ok, want)
		}
	}
	for _, bad := range []string{"/run/php/php-fpm.sock", "/run/php/fpm.sock", ""} {
		if got, ok := phpSocketCapability(bad); ok {
			t.Fatalf("%q -> %q, want no capability", bad, got)
		}
	}
}

func TestMergeCapabilitiesDeduplicates(t *testing.T) {
	got := mergeCapabilities([]string{"web-server", "PHP83_FPM"}, []string{"php83_fpm", " mysql "})
	for _, want := range []string{"web-server", "php83_fpm", "mysql"} {
		if !got[want] {
			t.Fatalf("merge lost %q: %v", want, got)
		}
	}
	if len(got) != 3 {
		t.Fatalf("merge = %v", got)
	}
}

// TestHostCapabilitiesSatisfyRequirements: nothing is installed, but the host
// provides everything the app asks for, so the install is allowed.
func TestHostCapabilitiesSatisfyRequirements(t *testing.T) {
	m := New(Deps{
		State: newMemoryState(),
		Jobs:  &fakeQueue{},
		HostCapabilities: func() []string {
			return []string{"web-server", "php83_fpm", "mysql"}
		},
	})
	mf := manifest.Manifest{
		ID: "phpmyadmin", Name: "phpMyAdmin", Version: "5.2.2", Build: "sao-r1",
		Kind: manifest.KindFiles, Requires: []string{"web-server", "php83_fpm", "mysql"},
	}
	if err := m.checkRequires(context.Background(), mf); err != nil {
		t.Fatalf("a host that provides everything was refused: %v", err)
	}
}

// TestHostCapabilitiesDoNotOverrideAMissingOne: a host with nginx but no MySQL
// still gets the MySQL refusal, and the message names only what is missing.
func TestHostCapabilitiesDoNotOverrideAMissingOne(t *testing.T) {
	m := New(Deps{
		State:            newMemoryState(),
		HostCapabilities: func() []string { return []string{"web-server"} },
	})
	mf := manifest.Manifest{Requires: []string{"web-server", "mysql"}}
	missing, err := m.missingRequires(context.Background(), mf)
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 1 || missing[0] != "mysql" {
		t.Fatalf("missing = %v, want [mysql]", missing)
	}
}

// TestStoppedAppStillCounts is covered in preflight_test; this keeps the two
// sources visibly separate: managed capabilities survive the host probe being
// empty.
func TestManagedCapabilitiesSurviveAnEmptyHost(t *testing.T) {
	st := newMemoryState()
	if err := st.Put(context.Background(), state.Record{
		ID: "nginx", State: state.Running, Capabilities: []string{"web-server"},
	}); err != nil {
		t.Fatal(err)
	}
	m := New(Deps{State: st, HostCapabilities: func() []string { return nil }})
	missing, err := m.missingRequires(context.Background(), manifest.Manifest{Requires: []string{"web-server"}})
	if err != nil || len(missing) != 0 {
		t.Fatalf("missing = %v err = %v", missing, err)
	}
}
