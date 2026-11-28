package appinstall

// A files app has no unit and no port: the install puts bytes on disk and points
// current/ at them. The two things worth proving are that nothing was registered
// with systemd, and that a second install switches the pointer instead of
// downloading again.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/appstore/manifest"
)

func filesApp(artefact []byte, url string) manifest.Manifest {
	sum := sha256.Sum256(artefact)
	return manifest.Manifest{
		ID: "phpmyadmin", Name: "phpMyAdmin", Version: "5.2.2", Build: "sao-r1",
		Kind: manifest.KindFiles,
		Install: manifest.Install{
			Type: "tarball", URL: url,
			SHA256: hex.EncodeToString(sum[:]), Size: int64(len(artefact)),
		},
		Capabilities: []string{"phpmyadmin"},
		Requires:     []string{"web-server", "php83_fpm", "mysql"},
		Uninstall:    manifest.Uninstall{Remove: []string{manifest.PrefixPlaceholder}},
	}
}

const filesURL = "https://example.invalid/phpmyadmin-5.2.2-sao-r1-linux-amd64.tar.gz"

func TestInstallFilesWritesBytesAndNoUnit(t *testing.T) {
	artefact := tarball(t, "ok")
	url := filesURL
	env := &fakeEnv{arch: "amd64", artefact: map[string][]byte{url: artefact}}
	h := newHarness(t, env)
	app := filesApp(artefact, url)

	if err := h.inst.Install(context.Background(), app, nil); err != nil {
		t.Fatalf("install: %v", err)
	}
	current := h.inst.Current("phpmyadmin")
	target, err := filepath.EvalSymlinks(current)
	if err != nil {
		t.Fatalf("current: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "conf", "nginx.conf")); err != nil {
		t.Fatalf("payload is not under current/: %v", err)
	}
	if _, err := os.Stat(h.inst.UnitPath("saopanel-phpmyadmin")); !os.IsNotExist(err) {
		t.Fatalf("a files app wrote a unit: %v", err)
	}
	for _, call := range env.calls {
		if !strings.HasPrefix(call, "daemon-reload") {
			t.Fatalf("a files app talked to systemd: %v", call)
		}
	}
}

func TestInstallFilesTwiceKeepsOneVersion(t *testing.T) {
	artefact := tarball(t, "ok")
	url := filesURL
	env := &fakeEnv{arch: "amd64", artefact: map[string][]byte{url: artefact}}
	h := newHarness(t, env)
	app := filesApp(artefact, url)

	for i := 0; i < 2; i++ {
		if err := h.inst.Install(context.Background(), app, nil); err != nil {
			t.Fatalf("install %d: %v", i+1, err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(h.inst.root, "phpmyadmin"))
	if err != nil {
		t.Fatal(err)
	}
	var versions int
	for _, e := range entries {
		if e.Name() == "current" || e.Name() == previousFile {
			continue
		}
		versions++
	}
	if versions != 1 {
		t.Fatalf("version trees = %d, want 1: the second install re-unpacked", versions)
	}
}
