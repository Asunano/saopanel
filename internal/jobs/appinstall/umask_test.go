//go:build linux

package appinstall

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestInstallDirectoriesTraverseUnderUmask077 pins the fresh-install bug:
// systemd's UMask=0077 and the container entrypoint's umask must not turn
// app-tree directories into 0700 root, because the config test runs as the
// service account. The explicit chmod in ensureAppTreeDir is what fixes it.
func TestInstallDirectoriesTraverseUnderUmask077(t *testing.T) {
	art := tarball(t, "#!/bin/sh\nexit 0\n")
	url := "https://github.com/o/r/releases/download/nginx-v1.31.9-sao-r1/nginx-1.31.9-sao-r1-linux-amd64.tar.gz"
	env := &fakeEnv{artefact: map[string][]byte{url: art}, probe: 200, arch: "amd64"}
	h := newHarness(t, env)
	m := appFor(h, art, url)

	previous := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(previous) })

	if err := h.inst.Install(context.Background(), m, nil); err != nil {
		t.Fatalf("Install under umask 077: %v", err)
	}
	for _, dir := range []string{
		filepath.Join(h.root, m.ID),
		h.versionDir(m),
		filepath.Join(h.versionDir(m), "sbin"),
		filepath.Join(h.versionDir(m), "conf"),
	} {
		fi, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("stat %s: %v", dir, err)
		}
		if !fi.IsDir() || fi.Mode().Perm() != 0o755 {
			t.Fatalf("%s mode = %v, want directory 0755", dir, fi.Mode())
		}
	}
}
