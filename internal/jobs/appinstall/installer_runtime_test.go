package appinstall

// The compatibility path for a manifest that predates runtime.executable.

import (
	"context"
	"testing"

	"saopanel/internal/appstore/manifest"
)

// TestLegacyRuntimeIsRefusedBeforeDownload: a scalar runtime keeps loading in
// the store, but install has to stop before fetching bytes that the unit could
// not run.
func TestLegacyRuntimeIsRefusedBeforeDownload(t *testing.T) {
	art := tarball(t, "#!/bin/sh\nexit 0\n")
	url := "https://github.com/o/r/releases/download/nginx-v1.31.9-sao-r1/nginx-1.31.9-sao-r1-linux-amd64.tar.gz"
	env := &fakeEnv{artefact: map[string][]byte{url: art}, probe: 200, arch: "amd64"}
	h := newHarness(t, env)
	m := appFor(h, art, url)
	m.Runtime = manifest.Runtime{Kind: "systemd"}
	err := h.inst.Install(context.Background(), m, nil)
	if err == nil {
		t.Fatal("legacy runtime was installed")
	}
	if code, _ := CodeOf(err); code != CodeRuntimeMissing {
		t.Fatalf("code = %s, want %s", code, CodeRuntimeMissing)
	}
	if len(env.calls) != 0 {
		t.Fatalf("the node was touched before runtime validation: %v", env.calls)
	}
}
