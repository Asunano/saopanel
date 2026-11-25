package appstore

import (
	"crypto/sha1"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/webapp"
)

func TestWriteAuthStoresOnlyAHash(t *testing.T) {
	dataDir := t.TempDir()
	user, password, err := writeAuth(dataDir, "phpmyadmin")
	if err != nil {
		t.Fatalf("writeAuth: %v", err)
	}
	body, err := os.ReadFile(webapp.AuthPath(dataDir, "phpmyadmin"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), password) {
		t.Fatal("the plaintext password is in the htpasswd file")
	}
	sum := sha1.Sum([]byte(password))
	want := user + ":{SHA}" + base64.StdEncoding.EncodeToString(sum[:]) + "\n"
	if string(body) != want {
		t.Fatalf("htpasswd = %q, want %q", body, want)
	}
	fi, err := os.Stat(webapp.AuthPath(dataDir, "phpmyadmin"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o, want 600", fi.Mode().Perm())
	}
}

func TestRenderWebAppConfigWritesNoDatabaseCredential(t *testing.T) {
	dataDir := t.TempDir()
	payload := filepath.Join(t.TempDir(), "payload")
	if err := os.MkdirAll(payload, 0o755); err != nil {
		t.Fatal(err)
	}
	mf := manifest.Manifest{ID: "phpmyadmin", Name: "phpMyAdmin"}
	if err := renderWebAppConfig(dataDir, mf, payload, "127.0.0.1", 13306); err != nil {
		t.Fatalf("render: %v", err)
	}
	body, err := os.ReadFile(filepath.Join(payload, "config.inc.php"))
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"['user']", "['password']", "dsn", "secret_key"} {
		if strings.Contains(strings.ToLower(string(body)), forbidden) {
			t.Fatalf("config.inc.php contains %q:\n%s", forbidden, body)
		}
	}
	if !strings.Contains(string(body), "'host'] = '127.0.0.1';") {
		t.Fatalf("host missing:\n%s", body)
	}
	if !strings.Contains(string(body), "'port'] = '13306';") {
		t.Fatalf("port missing:\n%s", body)
	}
	secret, err := os.ReadFile(webapp.SecretPath(dataDir, "phpmyadmin"))
	if err != nil {
		t.Fatal(err)
	}
	if len(strings.TrimSpace(string(secret))) < 32 {
		t.Fatalf("blowfish secret is too short: %q", secret)
	}
	fi, _ := os.Stat(webapp.SecretPath(dataDir, "phpmyadmin"))
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("secret mode = %o, want 600", fi.Mode().Perm())
	}
}

func TestWebAppDomainRefusesIP(t *testing.T) {
	if _, err := webAppDomain("23.94.128.9"); err == nil {
		t.Fatal("an IP was accepted for ACME")
	}
	if d, err := webAppDomain("PMA.Example.COM."); err != nil || d != "pma.example.com" {
		t.Fatalf("domain = %q, %v", d, err)
	}
}

func TestDatabaseEndpointDefaultsAndBounds(t *testing.T) {
	host, port, err := databaseEndpoint("", 0)
	if err != nil || host != "127.0.0.1" || port != 3306 {
		t.Fatalf("defaults = %q/%d, %v", host, port, err)
	}
	if _, _, err := databaseEndpoint("bad host", 3306); err == nil {
		t.Fatal("a host with a space was accepted")
	}
	if _, _, err := databaseEndpoint("127.0.0.1", 70000); err == nil {
		t.Fatal("an invalid port was accepted")
	}
}
