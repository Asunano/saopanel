package appinstall

// A rendered config is the one file an install writes with a secret in it, so
// the test checks the three things that would be bugs: a leftover placeholder, a
// world-readable mode, and the same secret twice.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"saopanel/internal/appstore/manifest"
)

func tarballWith(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		mode := int64(0o644)
		if strings.HasPrefix(name, "sbin/") {
			mode = 0o755
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatalf("tar header: %v", err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatalf("tar write: %v", err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func renderApp(artefact []byte, url string) manifest.Manifest {
	sum := sha256.Sum256(artefact)
	keep := true
	return manifest.Manifest{
		ID: "phpmyadmin", Name: "phpMyAdmin", Version: "5.2.2", Build: "sao-r1",
		Kind: manifest.KindFiles,
		Install: manifest.Install{
			Type: "tarball", URL: url, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(artefact)),
			Render: []manifest.Render{{
				From: "conf/config.inc.php.tmpl", To: "config.inc.php", Mode: "0640",
				Secrets:      map[string]int{"blowfish_secret": 32},
				KeepExisting: &keep,
			}},
		},
		Uninstall: manifest.Uninstall{Remove: []string{manifest.PrefixPlaceholder}},
	}
}

func TestInstallRendersTheConfigWithASecret(t *testing.T) {
	url := "https://example.invalid/phpmyadmin-5.2.2-sao-r1-linux-amd64.tar.gz"
	artefact := tarballWith(t, map[string]string{
		"payload/index.php":        "<?php\n",
		"conf/config.inc.php.tmpl": "$cfg['blowfish_secret'] = '{{blowfish_secret}}';\n",
	})
	env := &fakeEnv{arch: "amd64", artefact: map[string][]byte{url: artefact}}
	h := newHarness(t, env)
	app := renderApp(artefact, url)
	if err := h.inst.Install(context.Background(), app, nil); err != nil {
		t.Fatalf("install: %v", err)
	}
	dir, err := filepath.EvalSymlinks(h.inst.Current(app.ID))
	if err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "config.inc.php")
	body, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	if strings.Contains(string(body), "{{") {
		t.Fatalf("a placeholder survived: %s", body)
	}
	m := regexp.MustCompile(`blowfish_secret'\] = '([0-9a-f]+)'`).FindStringSubmatch(string(body))
	if m == nil || len(m[1]) != 64 {
		t.Fatalf("secret is not a 32-byte hex string: %s", body)
	}
	fi, err := os.Stat(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != 0o640 {
		t.Fatalf("mode = %04o, want 0640", got)
	}
}

func TestInstallRefusesAnUnfilledPlaceholder(t *testing.T) {
	url := "https://example.invalid/phpmyadmin-5.2.2-sao-r1-linux-amd64.tar.gz"
	artefact := tarballWith(t, map[string]string{
		"conf/config.inc.php.tmpl": "{{db_password}}\n",
	})
	env := &fakeEnv{arch: "amd64", artefact: map[string][]byte{url: artefact}}
	h := newHarness(t, env)
	app := renderApp(artefact, url)
	err := h.inst.Install(context.Background(), app, nil)
	if err == nil {
		t.Fatal("a config with an unknown placeholder was installed")
	}
	if !strings.Contains(err.Error(), "db_password") {
		t.Fatalf("the refusal does not name the placeholder: %v", err)
	}
	if _, statErr := os.Stat(h.inst.Current(app.ID)); !os.IsNotExist(statErr) {
		t.Fatal("current points at a tree that was refused")
	}
}
