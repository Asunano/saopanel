package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPanelIDDefaultsToHostname(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "absent.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	host, err := os.Hostname()
	if err != nil {
		t.Fatalf("hostname: %v", err)
	}
	if cfg.Panel.ID != strings.TrimSpace(host) {
		t.Fatalf("panel.id = %q, want hostname %q", cfg.Panel.ID, host)
	}
	if cfg.Panel.ID == "" {
		t.Fatal("panel.id must never be empty: the lease needs a holder identity")
	}
}

func TestPanelIDFromEnvWins(t *testing.T) {
	t.Setenv(PanelIDEnv, "panel-env")
	cfg, err := Load(filepath.Join(t.TempDir(), "absent.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Panel.ID != "panel-env" {
		t.Fatalf("panel.id = %q, want the environment override", cfg.Panel.ID)
	}
}

func TestPanelIDFromFile(t *testing.T) {
	path := writeTemp(t, "panel:\n  id: panel-a\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Panel.ID != "panel-a" {
		t.Fatalf("panel.id = %q, want panel-a", cfg.Panel.ID)
	}
}

func TestPanelIDRejectsUnsafeValues(t *testing.T) {
	for _, id := range []string{
		"has space",
		"has/slash",
		"quote'",
		"semi;colon",
		"line\nbreak",
		strings.Repeat("a", PanelIDMaxLen+1),
	} {
		t.Run(id, func(t *testing.T) {
			t.Setenv(PanelIDEnv, id)
			if _, err := Load(filepath.Join(t.TempDir(), "absent.yaml")); err == nil {
				t.Fatalf("panel.id %q accepted; want a startup error", id)
			}
		})
	}
}
