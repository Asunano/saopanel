package appinstall

// The install sequence, exercised end to end with a fake host: no systemd, no
// network, but the real download → checksum → unpack → config test → unit →
// probe → symlink path, including the failures that decide whether a retry is
// safe.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/appstore/manifest"
)

// fakeEnv is the host: it serves artefacts, records systemctl calls and lets a
// test decide what the config test and the probe answer.
type fakeEnv struct {
	artefact  map[string][]byte
	calls     []string
	failRun   bool
	probe     int
	arch      string
	runAsHook func() error
}

func (f *fakeEnv) Fetch(_ context.Context, url, dst string, limit int64) (int64, error) {
	body, ok := f.artefact[url]
	if !ok {
		return 0, fmt.Errorf("404 %s", url)
	}
	if int64(len(body)) > limit {
		return 0, fmt.Errorf("too large")
	}
	return int64(len(body)), os.WriteFile(dst, body, 0o600)
}

func (f *fakeEnv) Run(_ context.Context, path string, args ...string) (string, error) {
	if f.failRun {
		return "nginx: configuration file test failed", errors.New("exit 1")
	}
	if _, err := os.Stat(path); err != nil {
		return "", err
	}
	return "", nil
}

// RunAs records who the command was asked to run as, so a test can assert the
// config test happens as the service account and not as root.
func (f *fakeEnv) RunAs(_ context.Context, user, path string, args ...string) (string, error) {
	f.calls = append(f.calls, "runas "+user+" "+path)
	if f.runAsHook != nil {
		if err := f.runAsHook(); err != nil {
			return "", err
		}
	}
	return f.Run(context.Background(), path, args...)
}

func (f *fakeEnv) Systemctl(_ context.Context, args ...string) (string, error) {
	f.calls = append(f.calls, strings.Join(args, " "))
	if len(args) > 0 && args[0] == "is-active" {
		return "active\n", nil
	}
	if len(args) > 0 && args[0] == "is-failed" {
		return "failed\n", nil
	}
	return "", nil
}

func (f *fakeEnv) Probe(context.Context, string) (int, error) { return f.probe, nil }
func (f *fakeEnv) Arch() string                               { return f.arch }

// tarball builds a package with the layout the installer expects.
func tarball(t *testing.T, bin string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	write := func(name, body string, mode int64) {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatalf("tar header: %v", err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatalf("tar write: %v", err)
		}
	}
	write("sbin/nginx", bin, 0o755)
	write("conf/nginx.conf", "worker_processes 1;\n", 0o644)
	write("conf/mime.types", "text/html html;\n", 0o644)
	write("test.conf", "events {}\n", 0o644)
	write("manifest.json", `{"id":"nginx"}`, 0o644)
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func app(artefact []byte, url string) manifest.Manifest {
	sum := sha256.Sum256(artefact)
	return manifest.Manifest{
		ID: "nginx", Name: "Nginx", Version: "1.31.9", Build: "sao-r1",
		Runtime: manifest.Runtime{
			Kind:         "systemd",
			Executable:   "sbin/nginx",
			Args:         []string{"-c", "{prefix}/conf/nginx.conf", "-p", "{prefix}"},
			TestArgs:     []string{"-t", "-c", "{prefix}/conf/nginx.conf", "-p", "{prefix}"},
			ReloadSignal: "HUP",
			Capabilities: []string{"net_bind_service"},
		},
		Install: manifest.Install{
			Type: "tarball", URL: url,
			SHA256: hex.EncodeToString(sum[:]), Size: int64(len(artefact)),
			Mirrors: []string{"https://mirror.example.com/nginx-1.31.9-sao-r1-linux-amd64.tar.gz"},
		},
		Capabilities: []string{"http_v2"},
		Services:     []manifest.Service{{Unit: "saopanel-nginx", Ports: []int{18080}}},
		Uninstall: manifest.Uninstall{
			// Real paths are filled in by appFor: the plan validator refuses
			// anything that is not this app's own tree or its own unit.
			Remove: nil,
			Keep:   []string{"/SENTINEL-SITE-CONF"},
		},
	}
}

type harness struct {
	inst *Installer
	env  *fakeEnv
	root string
	unit string
}

// hostUnits is the file list of the real unit directory, so a test can prove it
// did not write there. The unit dir override is what makes that possible; a test
// that leaked into /etc would be invisible until a machine had stray units.
func hostUnits(t *testing.T) string {
	t.Helper()
	entries, err := os.ReadDir("/etc/systemd/system")
	if err != nil {
		return ""
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return strings.Join(names, ",")
}

func newHarness(t *testing.T, env *fakeEnv) *harness {
	t.Helper()
	before := hostUnits(t)
	t.Cleanup(func() {
		if after := hostUnits(t); after != before {
			t.Fatalf("the test changed /etc/systemd/system:\nbefore: %s\nafter:  %s", before, after)
		}
	})
	root := t.TempDir()
	unit := t.TempDir()
	// The service account has to exist: the installer chowns the runtime dirs to
	// it, and a wrong account is a broken unit rather than a warning.
	me, err := user.Current()
	if err != nil {
		t.Fatalf("current user: %v", err)
	}
	inst, err := New(Options{AppsRoot: root, UnitDir: unit, Env: env, ServiceUser: me.Username,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return &harness{inst: inst, env: env, root: root, unit: unit}
}

func (h *harness) versionDir(m manifest.Manifest) string {
	return filepath.Join(h.root, m.ID, m.Dir())
}

// TestInstallPutsEverythingInPlace is acceptance items 1 and 2's file half:
// versioned tree, unit, current symlink.
func TestInstallPutsEverythingInPlace(t *testing.T) {
	art := tarball(t, "#!/bin/sh\nexit 0\n")
	url := "https://github.com/o/r/releases/download/nginx-v1.31.9-sao-r1/nginx-1.31.9-sao-r1-linux-amd64.tar.gz"
	env := &fakeEnv{artefact: map[string][]byte{url: art}, probe: 200, arch: "amd64"}
	h := newHarness(t, env)
	m := appFor(h, art, url)

	var steps []string
	if err := h.inst.Install(context.Background(), m, func(p int, s string) { steps = append(steps, fmt.Sprintf("%d %s", p, s)) }); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.versionDir(m), "sbin/nginx")); err != nil {
		t.Fatalf("binary missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.unit, "saopanel-nginx.service")); err != nil {
		t.Fatalf("unit missing: %v", err)
	}
	target, err := os.Readlink(filepath.Join(h.root, "nginx", "current"))
	if err != nil || target != h.versionDir(m) {
		t.Fatalf("current -> %q, %v", target, err)
	}
	if len(steps) < 5 || steps[0] != "5 检查架构" {
		t.Fatalf("progress = %v", steps)
	}
	if !strings.Contains(strings.Join(env.calls, ";"), "enable --now saopanel-nginx") {
		t.Fatalf("unit was not enabled: %v", env.calls)
	}
	// The unit points at the symlink, never at a versioned directory, so an
	// upgrade needs no unit rewrite.
	body, _ := os.ReadFile(filepath.Join(h.unit, "saopanel-nginx.service"))
	if !strings.Contains(string(body), "current/sbin/nginx") {
		t.Fatalf("unit does not use current:\n%s", body)
	}
}

func TestConfigTestSeesCurrentSymlink(t *testing.T) {
	art := tarball(t, "#!/bin/sh\nexit 0\n")
	url := "https://github.com/o/r/releases/download/nginx-v1.31.9-sao-r1/nginx-1.31.9-sao-r1-linux-amd64.tar.gz"
	env := &fakeEnv{artefact: map[string][]byte{url: art}, probe: 200, arch: "amd64"}
	h := newHarness(t, env)
	m := appFor(h, art, url)
	env.runAsHook = func() error {
		target, err := os.Readlink(h.inst.Current(m.ID))
		if err != nil {
			return fmt.Errorf("current symlink: %w", err)
		}
		if target != h.versionDir(m) {
			return fmt.Errorf("current -> %q, want %q", target, h.versionDir(m))
		}
		return nil
	}
	if err := h.inst.Install(context.Background(), m, nil); err != nil {
		t.Fatalf("Install: %v", err)
	}
	target, err := os.Readlink(h.inst.Current(m.ID))
	if err != nil || target != h.versionDir(m) {
		t.Fatalf("current after install -> %q, %v", target, err)
	}
}

// TestMirrorFallback: acceptance item 3 — the first source is black-holed, the
// mirror still installs.
func TestMirrorFallback(t *testing.T) {
	art := tarball(t, "#!/bin/sh\n")
	dead := "https://github.com/o/r/releases/download/x/nginx-1.31.9-sao-r1-linux-amd64.tar.gz"
	mirror := "https://mirror.example.com/nginx-1.31.9-sao-r1-linux-amd64.tar.gz"
	env := &fakeEnv{artefact: map[string][]byte{mirror: art}, probe: 200, arch: "amd64"}
	h := newHarness(t, env)
	m := appFor(h, art, dead)

	if err := h.inst.Install(context.Background(), m, nil); err != nil {
		t.Fatalf("Install through the mirror: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.versionDir(m), "sbin/nginx")); err != nil {
		t.Fatal("mirror install left no binary")
	}
}

// TestChecksumMismatchLeavesNothing is acceptance item 4: a corrupted byte
// aborts before anything is unpacked or registered.
func TestChecksumMismatchLeavesNothing(t *testing.T) {
	good := tarball(t, "#!/bin/sh\n")
	corrupt := append([]byte{}, good...)
	corrupt[len(corrupt)/2] ^= 0xff
	url := "https://github.com/o/r/releases/download/x/nginx-1.31.9-sao-r1-linux-amd64.tar.gz"
	env := &fakeEnv{artefact: map[string][]byte{url: corrupt}, probe: 200, arch: "amd64"}
	h := newHarness(t, env)
	m := appFor(h, good, url) // manifest describes the good bytes

	err := h.inst.Install(context.Background(), m, nil)
	var ce *Error
	if !errors.As(err, &ce) || ce.Code != CodeChecksum {
		t.Fatalf("err = %v, want checksum_mismatch", err)
	}
	if _, statErr := os.Stat(h.versionDir(m)); !os.IsNotExist(statErr) {
		t.Fatal("a failed checksum left a version directory behind")
	}
	if _, statErr := os.Stat(filepath.Join(h.unit, "saopanel-nginx.service")); !os.IsNotExist(statErr) {
		t.Fatal("a failed checksum wrote a unit")
	}
	entries, _ := os.ReadDir(filepath.Join(h.root, "nginx"))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tar.gz") {
			t.Fatalf("archive left behind: %s", e.Name())
		}
	}
}

// TestUninstallRemovesOnlyListed is acceptance item 5's logic half.
func TestUninstallRemovesOnlyListed(t *testing.T) {
	art := tarball(t, "#!/bin/sh\n")
	url := "https://github.com/o/r/releases/download/x/nginx-1.31.9-sao-r1-linux-amd64.tar.gz"
	env := &fakeEnv{artefact: map[string][]byte{url: art}, probe: 200, arch: "amd64"}
	h := newHarness(t, env)
	m := appFor(h, art, url)
	if err := h.inst.Install(context.Background(), m, nil); err != nil {
		t.Fatalf("Install: %v", err)
	}

	keep := filepath.Join(h.root, "site-conf")
	if err := os.MkdirAll(keep, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(keep, "demo.conf"), []byte("server{}"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	m.Uninstall.Remove = []string{h.versionDir(m), filepath.Join(h.unit, "saopanel-nginx.service")}

	if err := h.inst.Uninstall(context.Background(), m, nil); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if _, err := os.Stat(h.versionDir(m)); !os.IsNotExist(err) {
		t.Fatal("version directory survived uninstall")
	}
	if _, err := os.Stat(filepath.Join(h.unit, "saopanel-nginx.service")); !os.IsNotExist(err) {
		t.Fatal("unit survived uninstall")
	}
	if _, err := os.Stat(filepath.Join(keep, "demo.conf")); err != nil {
		t.Fatal("uninstall touched site-conf")
	}
}

// TestUpgradeRollsBackWhenTheNewBinaryIsBad: acceptance item 6's failure half.
func TestUpgradeRollsBackWhenTheNewBinaryIsBad(t *testing.T) {
	oldArt := tarball(t, "#!/bin/sh\necho old\n")
	url := "https://github.com/o/r/releases/download/x/nginx-1.31.9-sao-r1-linux-amd64.tar.gz"
	env := &fakeEnv{artefact: map[string][]byte{url: oldArt}, probe: 200, arch: "amd64"}
	h := newHarness(t, env)
	m := appFor(h, oldArt, url)
	if err := h.inst.Install(context.Background(), m, nil); err != nil {
		t.Fatalf("Install: %v", err)
	}
	oldDir := h.versionDir(m)

	// A second version that unpacks but fails its config test.
	badArt := tarball(t, "#!/bin/sh\nexit 1\n")
	m2 := app(badArt, url)
	m2.Build = "sao-r2"
	m2.Install.SHA256 = sha256Hex(badArt)
	env.artefact[url] = badArt
	env.failRun = true

	if err := h.inst.Upgrade(context.Background(), m2, nil); err == nil {
		t.Fatal("upgrade accepted a binary that failed its config test")
	}
	target, err := os.Readlink(filepath.Join(h.root, "nginx", "current"))
	if err != nil || target != oldDir {
		t.Fatalf("current -> %q, want the old version %q", target, oldDir)
	}
	if _, err := os.Stat(h.versionDir(m2)); !os.IsNotExist(err) {
		t.Fatal("the failed version was left on disk")
	}
}

// TestBusyAppRefusesASecondInstall: one operation per app at a time.
func TestBusyAppRefusesASecondInstall(t *testing.T) {
	art := tarball(t, "#!/bin/sh\n")
	url := "https://github.com/o/r/releases/download/x/nginx-1.31.9-sao-r1-linux-amd64.tar.gz"
	env := &fakeEnv{artefact: map[string][]byte{url: art}, probe: 200, arch: "amd64"}
	h := newHarness(t, env)
	m := appFor(h, art, url)

	blocked := make(chan struct{})
	go func() {
		unlock, err := h.inst.lock(m.ID)
		if err == nil {
			close(blocked)
			<-timeAfter()
			unlock()
		}
	}()
	<-blocked
	err := h.inst.Install(context.Background(), m, nil)
	var ce *Error
	if !errors.As(err, &ce) || ce.Code != CodeBusy {
		t.Fatalf("err = %v, want app_busy", err)
	}
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func timeAfter() <-chan time.Time { return time.After(50 * time.Millisecond) }

// readDirNames lists a directory's entries.
func readDirNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out, nil
}

// appFor is the fixture plus a removal plan that passes the validator: this
// app's version tree and this app's unit, nothing else.
func appFor(h *harness, artefact []byte, url string) manifest.Manifest {
	m := app(artefact, url)
	m.Uninstall.Remove = []string{manifest.PrefixPlaceholder, h.inst.UnitPath(unitName(m))}
	return m
}
