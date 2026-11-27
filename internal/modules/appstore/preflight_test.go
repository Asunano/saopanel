package appstore

// An install whose requirements nothing provides is refused before a job exists.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/appstore/state"
	"saopanel/internal/jobs"
	"saopanel/internal/jobs/appinstall"
)

func TestInstallWithoutTheEnvironmentIsRefused(t *testing.T) {
	st := newMemoryState()
	m := New(Deps{State: st, Jobs: &fakeQueue{}})
	mf := manifest.Manifest{
		ID: "phpmyadmin", Name: "phpMyAdmin", Version: "5.2.2", Build: "sao-r1",
		Kind: manifest.KindFiles, Requires: []string{"web-server", "php83_fpm", "mysql"},
	}

	err := m.install(context.Background(), mf)
	var coded *appinstall.Error
	if !errors.As(err, &coded) || coded.Code != CodeEnvironmentMissing {
		t.Fatalf("err = %v, want %s", err, CodeEnvironmentMissing)
	}
	for _, want := range []string{"web-server", "php83_fpm", "mysql"} {
		if !strings.Contains(coded.Error(), want) {
			t.Fatalf("the refusal does not name %q: %v", want, coded)
		}
	}
}

func TestInstallWithTheEnvironmentQueuesTheJob(t *testing.T) {
	st := newMemoryState()
	if err := st.Put(context.Background(), state.Record{
		ID: "php-fpm", State: state.Running, Capabilities: []string{"php83_fpm"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Put(context.Background(), state.Record{
		ID: "nginx", State: state.Stopped, Capabilities: []string{"web-server"},
	}); err != nil {
		t.Fatal(err)
	}
	m := New(Deps{State: st, Jobs: &fakeQueue{}})
	mf := manifest.Manifest{
		ID: "phpmyadmin", Name: "phpMyAdmin", Version: "5.2.2", Build: "sao-r1",
		Kind: manifest.KindFiles, Requires: []string{"web-server", "php83_fpm"},
	}
	if err := m.install(context.Background(), mf); err != nil {
		t.Fatalf("install was refused with the requirements met: %v", err)
	}
}

// TestStoppedAppsStillProvideCapabilities: a stopped nginx still serves the
// files it was installed for the moment it is started, and forcing an operator
// to start it before installing phpMyAdmin would be theatre.
func TestStoppedAppsStillProvideCapabilities(t *testing.T) {
	st := newMemoryState()
	if err := st.Put(context.Background(), state.Record{
		ID: "nginx", State: state.Stopped, Capabilities: []string{"web-server"},
	}); err != nil {
		t.Fatal(err)
	}
	m := New(Deps{State: st})
	missing, err := m.missingRequires(context.Background(), manifest.Manifest{Requires: []string{"web-server"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 0 {
		t.Fatalf("missing = %v", missing)
	}
}

// TestFilesAppHasNoLifecycle: start/stop on a files app would aim at a unit that
// is not its own.
func TestFilesAppHasNoLifecycle(t *testing.T) {
	m := New(Deps{State: newMemoryState(), Jobs: &fakeQueue{}})
	err := m.lifecycle(context.Background(), manifest.Manifest{
		ID: "phpmyadmin", Name: "phpMyAdmin", Version: "5.2.2", Build: "sao-r1",
		Kind: manifest.KindFiles,
	}, jobs.KindAppStart)
	if err == nil {
		t.Fatal("a files app accepted a lifecycle command")
	}
}
