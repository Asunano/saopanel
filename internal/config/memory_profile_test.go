package config

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestLoadMemoryProfileDefaultsAndNormalizes(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
		tiny bool
	}{
		{name: "missing", body: "data_dir: /srv/saopanel\n", want: "standard"},
		{name: "empty", body: "memory_profile: \"  \"\n", want: "standard"},
		{name: "standard", body: "memory_profile: standard\n", want: "standard"},
		{name: "tiny", body: "memory_profile: tiny\n", want: "tiny", tiny: true},
		{name: "trim lowercase", body: "memory_profile: \"  TiNy  \"\n", want: "tiny", tiny: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := Load(writeTemp(t, tc.body))
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if cfg.MemoryProfile != tc.want {
				t.Fatalf("memory_profile = %q, want %q", cfg.MemoryProfile, tc.want)
			}
			if got := cfg.TinyMemoryProfile(); got != tc.tiny {
				t.Fatalf("TinyMemoryProfile() = %v, want %v", got, tc.tiny)
			}
		})
	}
	if got := (Config{MemoryProfile: " TINY "}).TinyMemoryProfile(); !got {
		t.Fatal("TinyMemoryProfile must trim and fold case")
	}
}

func TestLoadRejectsInvalidMemoryProfile(t *testing.T) {
	_, err := Load(writeTemp(t, "memory_profile: huge\n"))
	if err == nil || !strings.Contains(err.Error(), "memory_profile must be standard or tiny") {
		t.Fatalf("error = %v, want memory_profile validation error", err)
	}
}

func TestPanelSettingsMemoryProfileSavePreservesUnknown(t *testing.T) {
	path := writeTemp(t, "# keep\nmemory_profile: standard\ndata_dir: /srv/saopanel\nfuture_key: keep\n")
	update := PanelSettingsUpdate{
		LogLevel:      "debug",
		MemoryProfile: " TiNy ",
		HTTPPort:      18080,
		AllowedIPs:    []string{},
		TrustedProxies: []string{
			"127.0.0.1/32",
		},
		PanelTLS: PanelTLSSettings{Listen: ":8443", SelfSigned: true},
		Docker:   DockerSettings{AllowedContainers: []string{}},
	}
	if err := SavePanelSettings(path, update); err != nil {
		t.Fatalf("save tiny: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{"# keep", "future_key: keep", "memory_profile: tiny"} {
		if !strings.Contains(text, want) {
			t.Fatalf("saved file lost %q:\n%s", want, text)
		}
	}
	var cfg Config
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("decode saved file: %v", err)
	}
	if cfg.MemoryProfile != "tiny" || cfg.DataDir != "/srv/saopanel" {
		t.Fatalf("saved config = memory_profile %q, data_dir %q", cfg.MemoryProfile, cfg.DataDir)
	}
}

func TestPanelSettingsMemoryProfileReadNormalizeAndValidate(t *testing.T) {
	empty := writeTemp(t, "")
	view, err := ReadPanelSettings(empty)
	if err != nil {
		t.Fatalf("read empty: %v", err)
	}
	if view.MemoryProfile != "standard" {
		t.Fatalf("default memory_profile = %q, want standard", view.MemoryProfile)
	}
	clean := writeTemp(t, "memory_profile: tiny\ndata_dir: /srv/saopanel\n")
	view, err = ReadPanelSettings(clean)
	if err != nil || view.MemoryProfile != "tiny" {
		t.Fatalf("read tiny = %q, %v", view.MemoryProfile, err)
	}
	update := PanelSettingsUpdate{
		LogLevel:       "debug",
		MemoryProfile:  "",
		HTTPPort:       18080,
		AllowedIPs:     []string{},
		TrustedProxies: []string{},
		PanelTLS:       PanelTLSSettings{Listen: ":8443", SelfSigned: true},
		Docker:         DockerSettings{AllowedContainers: []string{}},
	}
	if err := SavePanelSettings(clean, update); err != nil {
		t.Fatalf("save empty: %v", err)
	}
	view, err = ReadPanelSettings(clean)
	if err != nil || view.MemoryProfile != "standard" {
		t.Fatalf("empty save reads %q, %v; want standard", view.MemoryProfile, err)
	}
	before, err := os.ReadFile(clean)
	if err != nil {
		t.Fatal(err)
	}
	update.MemoryProfile = "huge"
	if err := SavePanelSettings(clean, update); err == nil ||
		!strings.Contains(err.Error(), "memory_profile must be standard or tiny") {
		t.Fatalf("invalid memory_profile error = %v", err)
	}
	after, err := os.ReadFile(clean)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("invalid memory_profile modified the file")
	}
}
