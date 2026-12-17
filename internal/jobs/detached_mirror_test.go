package jobs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDetachedSpecMirrorModeRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spec.json")
	spec := DetachedSpec{JobID: "j1", Kind: "app.install", MirrorMode: "mirror"}
	if err := WriteDetachedSpec(path, spec); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"mirror_mode":"mirror"`) {
		t.Fatalf("spec json = %s, want mirror_mode", raw)
	}
	got, err := ReadDetachedSpec(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.MirrorMode != "mirror" {
		t.Fatalf("mirror mode = %q, want mirror", got.MirrorMode)
	}

	spec.MirrorMode = ""
	if err := WriteDetachedSpec(path, spec); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "mirror_mode") {
		t.Fatalf("empty mirror_mode was serialized: %s", raw)
	}
}
