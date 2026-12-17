package main

import (
	"os"
	"testing"

	"saopanel/internal/appstore/index"
)

func TestApplyAppIndexDefaults(t *testing.T) {
	t.Setenv(index.EnvURL, "")
	t.Setenv(index.EnvPublicKey, "")
	applyAppIndexDefaults()
	if got := os.Getenv(index.EnvURL); got != index.DefaultURL {
		t.Fatalf("default URL = %q", got)
	}
	if got := os.Getenv(index.EnvPublicKey); got != index.DefaultPublicKey {
		t.Fatalf("default key = %q", got)
	}

	t.Setenv(index.EnvURL, "local")
	t.Setenv(index.EnvPublicKey, index.DefaultPublicKey)
	applyAppIndexDefaults()
	if os.Getenv(index.EnvURL) != "" || os.Getenv(index.EnvPublicKey) != "" {
		t.Fatalf("local opt-out left env: %q / %q", os.Getenv(index.EnvURL), os.Getenv(index.EnvPublicKey))
	}

	t.Setenv(index.EnvURL, "https://apps.example.test/index.json")
	t.Setenv(index.EnvPublicKey, "")
	applyAppIndexDefaults()
	if got := os.Getenv(index.EnvURL); got != "https://apps.example.test/index.json" {
		t.Fatalf("partial override URL = %q", got)
	}
	if got := os.Getenv(index.EnvPublicKey); got != "" {
		t.Fatalf("partial override invented key %q", got)
	}
}
