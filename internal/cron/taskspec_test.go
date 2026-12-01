package cron

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestURLLiteralsAreRefusedByDefault: the static half of the SSRF guard must
// refuse the addresses a first attempt reaches for.
func TestURLLiteralsAreRefusedByDefault(t *testing.T) {
	for _, raw := range []string{
		"http://127.0.0.1:8080/",
		"http://127.1.2.3/",
		"http://localhost/",
		"http://app.localhost/",
		"http://10.0.0.5/",
		"http://192.168.1.1/",
		"http://169.254.169.254/latest/meta-data",
		"http://[::1]/",
		"http://[fe80::1]/",
		"http://0.0.0.0/",
		"http://100.100.100.200/",
		"http://metadata.google.internal/",
	} {
		if err := CheckHTTPURL(raw, false); err == nil {
			t.Fatalf("%s was accepted without allow_private", raw)
		}
	}
}

func TestURLPublicAndPrivateOptIn(t *testing.T) {
	if err := CheckHTTPURL("https://example.com/health", false); err != nil {
		t.Fatalf("public URL rejected: %v", err)
	}
	if err := CheckHTTPURL("http://10.0.0.5:8080/", true); err != nil {
		t.Fatalf("private URL rejected with allow_private: %v", err)
	}
	// Metadata is never a permitted destination, even with the opt-in.
	if err := CheckHTTPURL("http://169.254.169.254/", true); err == nil {
		t.Fatal("metadata endpoint accepted with allow_private")
	}
}

func TestURLSchemeAndUserinfo(t *testing.T) {
	for _, raw := range []string{
		"ftp://example.com/file",
		"file:///etc/passwd",
		"http://user:pass@example.com/",
		"http:///nohost",
	} {
		if err := CheckHTTPURL(raw, true); err == nil {
			t.Fatalf("%s was accepted", raw)
		}
	}
	if err := CheckHTTPURL("http://[::1", true); err == nil {
		t.Fatal("a malformed host was accepted")
	}
}

// TestBackupParamsAreBounded: relative paths, a destination inside the source
// and an out-of-range keep are all refused before a job exists.
func TestBackupParamsAreBounded(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "site")
	dest := filepath.Join(base, "backups")
	if _, err := NormalizeParams(Params{Type: "backup", Source: "relative", Dest: "/tmp/b"}); err == nil {
		t.Fatal("relative source accepted")
	}
	if _, err := NormalizeParams(Params{Type: "backup", Source: src, Dest: filepath.Join(src, "backups")}); err == nil {
		t.Fatal("destination inside source accepted")
	}
	if _, err := NormalizeParams(Params{Type: "backup", Source: src, Dest: dest, Keep: 99}); err == nil {
		t.Fatal("keep=99 accepted")
	}
	p, err := NormalizeParams(Params{Type: "backup", Source: src, Dest: dest})
	if err != nil {
		t.Fatal(err)
	}
	if p.Keep != DefaultKeep || p.Prefix != "site" {
		t.Fatalf("defaults = keep %d prefix %q", p.Keep, p.Prefix)
	}
}

// TestLogTargetStaysInsideItsRoots: the pattern is a file name, and the path is
// checked against the roots the panel supplied.
func TestLogTargetStaysInsideItsRoots(t *testing.T) {
	root := t.TempDir()
	if _, err := NormalizeLogParams(Params{Type: "log", Path: filepath.Join(root, "logs"), Pattern: "*.log"},
		[]string{filepath.Join(root, "allowed")}); err == nil {
		t.Fatal("a path outside the supplied log roots was accepted")
	}
	p, err := NormalizeLogParams(Params{Type: "log", Path: filepath.Join(root, "logs"), Pattern: "*.log"}, []string{root})
	if err != nil {
		t.Fatal(err)
	}
	if p.OlderThanDays != 30 {
		t.Fatalf("older_than_days = %d, want 30", p.OlderThanDays)
	}
	if _, err := NormalizeLogParams(Params{Type: "log", Path: root, Pattern: "../*.log"}, []string{root}); err == nil {
		t.Fatal("a pattern with a separator was accepted")
	}
	if _, err := NormalizeLogParams(Params{Type: "log", Path: root, Pattern: "["}, []string{root}); err == nil {
		t.Fatal("a malformed glob was accepted")
	}
}

func TestURLHeadersCannotSmuggleTheHost(t *testing.T) {
	for _, headers := range []map[string]string{
		{"Host": "evil"},
		{"Content-Length": "1"},
		{"X-Test": "a\r\nInjected: 1"},
	} {
		_, err := NormalizeParams(Params{Type: "url", URL: "https://example.com/", Headers: headers})
		if err == nil {
			t.Fatalf("headers %v were accepted", headers)
		}
	}
}

func TestEmptyTypeIsShell(t *testing.T) {
	p, err := NormalizeParams(Params{})
	if err != nil {
		t.Fatal(err)
	}
	if p.Type != string(TypeShell) {
		t.Fatalf("type = %q", p.Type)
	}
}

func TestLogRootsHasThePanelTree(t *testing.T) {
	roots := LogRoots("/opt/panel/log")
	if len(roots) < 2 || !strings.HasSuffix(roots[0], "log") {
		t.Fatalf("roots = %v", roots)
	}
}
