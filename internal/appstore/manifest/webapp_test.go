package manifest

import "testing"

func webAppManifest() Manifest {
	return Manifest{
		ID: "phpmyadmin", Name: "phpMyAdmin", Version: "5.2.2", Build: "sao-r1",
		Kind: KindWebApp,
		Web: &Web{Root: "/www/phpmyadmin", Auth: "basic", TLS: true,
			HSTS: false, AdminOnly: true, PHPVersion: "8.3"},
		Install: Install{Type: "tarball", URL: "https://example.test/phpmyadmin-5.2.2-sao-r1-linux-amd64.tar.gz",
			SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", Size: 1},
		Uninstall: Uninstall{Remove: []string{"{prefix}"}},
	}
}

func TestWebAppManifestValidatesWithoutAServiceRuntime(t *testing.T) {
	m := webAppManifest()
	if err := m.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if !m.IsWebApp() {
		t.Fatal("IsWebApp = false")
	}
}

func TestWebAppManifestRefusesAServiceRuntime(t *testing.T) {
	m := webAppManifest()
	m.Runtime = Runtime{Executable: "sbin/php-fpm"}
	if err := m.Validate(); err == nil {
		t.Fatal("a webapp with a service runtime was accepted")
	}
}

func TestWebAppManifestRequiresBasicAuthAndARoot(t *testing.T) {
	m := webAppManifest()
	m.Web.Auth = "none"
	if err := m.Validate(); err == nil {
		t.Fatal("web.auth=none was accepted")
	}
	m = webAppManifest()
	m.Web.Root = "www/phpmyadmin"
	if err := m.Validate(); err == nil {
		t.Fatal("a relative web root was accepted")
	}
}

func TestServiceManifestStillDefaultsToService(t *testing.T) {
	m := Manifest{ID: "nginx", Version: "1.31.9", Build: "sao-r3",
		Install: Install{Type: "tarball", URL: "https://example.test/nginx-1.31.9-sao-r3-linux-amd64.tar.gz",
			SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", Size: 1},
		Uninstall: Uninstall{Remove: []string{"{prefix}"}},
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if m.IsWebApp() {
		t.Fatal("a manifest without kind became a webapp")
	}
}
