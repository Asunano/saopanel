package config

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"os"
	"strings"
	"testing"
)

func TestUpdateDefaults(t *testing.T) {
	cfg, err := Load(writeTemp(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.ResolvedUpdate()
	if !got.Enabled || got.Channel != "stable" ||
		got.URL != DefaultUpdateURL || got.IntervalHours != DefaultUpdateIntervalHours {
		t.Fatalf("defaults = %+v", got)
	}
	if u := got.ResolveUpdateURL(); u != "https://github.com/Asunano/saopanel/releases/latest/download/versions.json" {
		t.Fatalf("resolved url = %q", u)
	}
}

func TestUpdateExplicitEmptyURLDisables(t *testing.T) {
	cfg, err := Load(writeTemp(t, "update:\n  url: \"\"\n  channel: beta\n"))
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.ResolvedUpdate()
	if got.URL != "" || got.Channel != "beta" {
		t.Fatalf("explicit empty url = %+v", got)
	}
}

func TestUpdateEnvOverrides(t *testing.T) {
	path := writeTemp(t, "update:\n  channel: stable\n  url: https://example.com/stable/versions.json\n")
	t.Setenv("SAOPANEL_UPDATE_ENABLED", "off")
	t.Setenv("SAOPANEL_UPDATE_CHANNEL", "beta")
	t.Setenv("SAOPANEL_UPDATE_URL", "http://127.0.0.1:9000/versions.json")
	t.Setenv("SAOPANEL_UPDATE_INTERVAL_HOURS", "6")
	t.Setenv("SAOPANEL_RELEASE_PUBKEY", writePubKey(t, "raw"))

	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.ResolvedUpdate()
	if got.Enabled || got.Channel != "beta" || got.IntervalHours != 6 {
		t.Fatalf("env = %+v", got)
	}
	if got.URL != "http://127.0.0.1:9000/versions.json" || got.PubKey == "" {
		t.Fatalf("url/pubkey = %q/%q", got.URL, got.PubKey)
	}
}

func TestUpdateValidation(t *testing.T) {
	valid := UpdateSettings{
		Enabled: true, Channel: "beta",
		URL:    "https://github.com/Asunano/saopanel/releases/latest/download/versions.json",
		PubKey: "", IntervalHours: 24,
	}
	if err := ValidateUpdateSettings(valid); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*UpdateSettings){
		"channel":  func(v *UpdateSettings) { v.Channel = "nightly" },
		"scheme":   func(v *UpdateSettings) { v.URL = "http://example.com/versions.json" },
		"path":     func(v *UpdateSettings) { v.URL = "https://example.com/feed.json" },
		"interval": func(v *UpdateSettings) { v.IntervalHours = 200 },
		"pubkey":   func(v *UpdateSettings) { v.PubKey = "not-a-key" },
	}
	for name, mutate := range cases {
		in := valid
		mutate(&in)
		if err := ValidateUpdateSettings(in); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
}

func TestUpdatePubKeyEncodings(t *testing.T) {
	for _, kind := range []string{"raw", "der", "pem", "b64pem"} {
		in := UpdateSettings{
			Enabled: true, Channel: "stable",
			URL:    "https://github.com/Asunano/saopanel/releases/latest/download/versions.json",
			PubKey: writePubKey(t, kind), IntervalHours: 24,
		}
		if err := ValidateUpdateSettings(in); err != nil {
			t.Fatalf("%s key: %v", kind, err)
		}
	}
}

func TestSaveUpdateSettingsPreservesOtherKeys(t *testing.T) {
	path := writeTemp(t, "# keep me\ndata_dir: /srv/saopanel\nupdate:\n  # keep the interval note\n  interval_hours: 6\n")
	err := SaveUpdateSettings(path, UpdateSettings{
		Enabled: false, Channel: "beta",
		URL:    "https://github.com/Asunano/saopanel/releases/latest/download/versions.json",
		PubKey: "", IntervalHours: 6,
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{"# keep me", "# keep the interval note", "interval_hours: 6"} {
		if !strings.Contains(text, want) {
			t.Fatalf("saved file lost %q:\n%s", want, text)
		}
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.ResolvedUpdate()
	if got.Enabled || got.Channel != "beta" || got.URL != "https://github.com/Asunano/saopanel/releases/latest/download/versions.json" {
		t.Fatalf("saved = %+v", got)
	}
}

func TestLoadRejectsBadUpdateChannel(t *testing.T) {
	if _, err := Load(writeTemp(t, "update:\n  channel: nightly\n")); err == nil {
		t.Fatal("invalid channel must fail startup")
	}
}

func writePubKey(t *testing.T, kind string) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	switch kind {
	case "raw":
		return base64.StdEncoding.EncodeToString(pub)
	case "der":
		return base64.StdEncoding.EncodeToString(der)
	case "pem":
		return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	case "b64pem":
		return base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	default:
		t.Fatalf("unknown key kind %q", kind)
		return ""
	}
}
