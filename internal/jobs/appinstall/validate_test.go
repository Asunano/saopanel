package appinstall

// Reload is where a lifecycle verb either means something or is refused. The
// answers have to come from here rather than from systemd's error text, because
// "Job type reload is not applicable" tells an operator nothing.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestReloadRefusesWhatItCannotReload(t *testing.T) {
	art := tarball(t, "#!/bin/sh\nexit 0\n")
	url := "https://github.com/o/r/releases/download/nginx-v1.31.9-sao-r1/nginx-1.31.9-sao-r1-linux-amd64.tar.gz"
	h := newHarness(t, &fakeEnv{artefact: map[string][]byte{url: art}, probe: 200, arch: "amd64"})
	m := appFor(h, art, url)
	if err := h.inst.Install(context.Background(), m, nil); err != nil {
		t.Fatalf("install: %v", err)
	}

	noSignal := m
	noSignal.Runtime.ReloadSignal = ""
	err := h.inst.Reload(context.Background(), noSignal)
	var coded *Error
	if !errors.As(err, &coded) || coded.Code != CodeManifest {
		t.Fatalf("reload without a signal = %v, want %s", err, CodeManifest)
	}

	if err := h.inst.Reload(context.Background(), m); err != nil {
		t.Fatalf("reload with a signal: %v", err)
	}

	if err := os.Remove(filepath.Join(h.inst.Current(m.ID))); err != nil {
		t.Fatal(err)
	}
	if err := h.inst.Reload(context.Background(), m); err == nil {
		t.Fatal("reload of an app with no current/ was accepted")
	}
}
