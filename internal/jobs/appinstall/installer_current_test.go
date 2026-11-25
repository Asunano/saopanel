package appinstall

import (
	"context"
	"fmt"
	"os"
	"testing"
)

func TestConfigTestSeesCurrentSymlink(t *testing.T) {
	art := tarball(t, "#!/bin/sh\nexit 0\n")
	url := "https://github.com/o/r/releases/download/nginx-v1.31.9-sao-r1/nginx-1.31.9-sao-r1-linux-amd64.tar.gz"
	env := &fakeEnv{artefact: map[string][]byte{url: art}, probe: 200, arch: "amd64"}
	h := newHarness(t, env)
	m := appFor(h, art, url)
	env.runAsHook = func() error {
		target, err := os.Readlink(h.inst.Current(m.ID))
		if err != nil {
			return fmt.Errorf("current symlink: %w", err)
		}
		if target != h.versionDir(m) {
			return fmt.Errorf("current -> %q, want %q", target, h.versionDir(m))
		}
		return nil
	}
	if err := h.inst.Install(context.Background(), m, nil); err != nil {
		t.Fatalf("Install: %v", err)
	}
	target, err := os.Readlink(h.inst.Current(m.ID))
	if err != nil || target != h.versionDir(m) {
		t.Fatalf("current after install -> %q, %v", target, err)
	}
}
