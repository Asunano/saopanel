package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"saopanel/internal/core/mirror"
)

func TestMirrorModeDefaultsToAuto(t *testing.T) {
	cfg, err := Load(writeTemp(t, ""))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Mirror.Mode != mirror.ModeAuto || cfg.ResolvedMirrorMode() != mirror.ModeAuto {
		t.Fatalf("default mode = %q/%q", cfg.Mirror.Mode, cfg.ResolvedMirrorMode())
	}
	got, err := ReadMirrorSettings(filepath.Join(t.TempDir(), "absent.yaml"))
	if err != nil || got.Mode != mirror.ModeAuto {
		t.Fatalf("ReadMirrorSettings(absent) = %+v, %v", got, err)
	}
}

func TestMirrorModeAcceptsThreeModes(t *testing.T) {
	for _, want := range []string{mirror.ModeAuto, mirror.ModeDirect, mirror.ModeMirror} {
		cfg, err := Load(writeTemp(t, "mirror:\n  mode: "+want+"\n"))
		if err != nil {
			t.Fatalf("load %s: %v", want, err)
		}
		if cfg.ResolvedMirrorMode() != want || cfg.Mirror.Mode != want {
			t.Fatalf("mode %s = %q/%q", want, cfg.Mirror.Mode, cfg.ResolvedMirrorMode())
		}
		got, err := ReadMirrorSettings(writeTemp(t, "mirror:\n  mode: "+want+"\n"))
		if err != nil || got.Mode != want {
			t.Fatalf("read %s = %+v, %v", want, got, err)
		}
	}
	if err := ValidateMirrorMode(mirror.ModeDirect); err != nil {
		t.Fatalf("ValidateMirrorMode: %v", err)
	}
}

func TestMirrorModeRejectsInvalidOnLoad(t *testing.T) {
	if _, err := Load(writeTemp(t, "mirror:\n  mode: nightly\n")); err == nil {
		t.Fatal("invalid mirror mode must fail startup validation")
	}
	if err := ValidateMirrorMode("nightly"); err == nil {
		t.Fatal("ValidateMirrorMode accepted an invalid value")
	}
	path := writeTemp(t, "mirror:\n  mode: nightly\n")
	before, _ := os.ReadFile(path)
	if _, err := ReadMirrorSettings(path); err == nil {
		t.Fatal("ReadMirrorSettings accepted an invalid stored value")
	}
	if err := SaveMirrorSettings(path, "nightly"); err == nil {
		t.Fatal("SaveMirrorSettings accepted an invalid value")
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("rejected save changed the file")
	}
}

func TestSaveMirrorSettingsPreservesOtherKeysCommentsAndUnknown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel.yaml")
	body := "# top comment\ndata_dir: /srv/saopanel\nunknown_key: keep-me\nmirror:\n  # keep mirror note\n  mode: auto\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveMirrorSettings(path, " Mirror "); err != nil {
		t.Fatalf("save: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{"# top comment", "# keep mirror note", "data_dir: /srv/saopanel", "unknown_key: keep-me", "mode: mirror"} {
		if !strings.Contains(text, want) {
			t.Fatalf("saved file lost %q:\n%s", want, text)
		}
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse saved: %v", err)
	}
	block, _ := doc["mirror"].(map[string]any)
	if block["mode"] != "mirror" {
		t.Fatalf("saved mode = %#v", doc["mirror"])
	}
	got, err := ReadMirrorSettings(path)
	if err != nil || got.Mode != mirror.ModeMirror {
		t.Fatalf("ReadMirrorSettings after save = %+v, %v", got, err)
	}
}

func TestSaveMirrorSettingsCreatesBlock(t *testing.T) {
	path := writeTemp(t, "# keep\ndata_dir: /srv/saopanel\n")
	if err := SaveMirrorSettings(path, ""); err != nil {
		t.Fatalf("save: %v", err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load saved: %v", err)
	}
	if cfg.ResolvedMirrorMode() != mirror.ModeAuto {
		t.Fatalf("saved default mode = %q", cfg.ResolvedMirrorMode())
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "# keep") || !strings.Contains(string(raw), "mode: auto") {
		t.Fatalf("saved config = %s", raw)
	}
}
