package agentcore

// setpriv lives in /usr/bin on Debian and in /bin on Alpine. The config test
// must find it on both, and must not invent a path when it is absent.

import (
	"os"
	"os/user"
	"path/filepath"
	"testing"
)

// withSetprivCandidates points the resolver at fakes and restores it afterwards.
// Tests in this package run sequentially, so the package variable is safe.
func withSetprivCandidates(t *testing.T, candidates ...string) {
	t.Helper()
	restore := setprivCandidates
	setprivCandidates = candidates
	t.Cleanup(func() { setprivCandidates = restore })
}

func writeExec(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), mode); err != nil {
		t.Fatal(err)
	}
	// WriteFile's mode is masked by umask; set the exact bits the test asserts.
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// TestResolveSetprivPrefersUsrBin: a Debian layout has both /usr/bin and /bin
// (the latter usually a symlink), and the first candidate wins.
func TestResolveSetprivPrefersUsrBin(t *testing.T) {
	dir := t.TempDir()
	usrBin := filepath.Join(dir, "usr", "bin", "setpriv")
	alpineBin := filepath.Join(dir, "bin", "setpriv")
	writeExec(t, usrBin, 0o755)
	writeExec(t, alpineBin, 0o755)
	withSetprivCandidates(t, usrBin, alpineBin)

	if got := resolveSetpriv(); got != usrBin {
		t.Fatalf("both layouts present: resolveSetpriv() = %q, want %q", got, usrBin)
	}
}

// TestResolveSetprivFallsBackToBin: Alpine's util-linux package installs
// setpriv in /bin and there is nothing at /usr/bin/setpriv.
func TestResolveSetprivFallsBackToBin(t *testing.T) {
	dir := t.TempDir()
	usrBin := filepath.Join(dir, "usr", "bin", "setpriv")
	alpineBin := filepath.Join(dir, "bin", "setpriv")
	writeExec(t, alpineBin, 0o755)
	withSetprivCandidates(t, usrBin, alpineBin)

	got := resolveSetpriv()
	if got != alpineBin {
		t.Fatalf("Alpine layout: resolveSetpriv() = %q, want %q", got, alpineBin)
	}
	if !isExecutableFile(got) {
		t.Fatalf("resolved path %q is not an executable regular file", got)
	}
}

// TestResolveSetprivSkipsNonExecutableCandidate: a file at the right path but
// without an execute bit is not a usable helper; the resolver keeps looking.
func TestResolveSetprivSkipsNonExecutableCandidate(t *testing.T) {
	dir := t.TempDir()
	notExec := filepath.Join(dir, "usr", "bin", "setpriv")
	writeExec(t, notExec, 0o644)
	withSetprivCandidates(t, notExec)
	// An empty PATH so the fallback cannot rescue the candidate.
	t.Setenv("PATH", t.TempDir())

	if got := resolveSetpriv(); got != "" {
		t.Fatalf("non-executable candidate: resolveSetpriv() = %q, want empty", got)
	}
}

// TestResolveSetprivAbsent: no candidate and no PATH hit means the caller must
// fall back to running as itself, exactly as before.
func TestResolveSetprivAbsent(t *testing.T) {
	withSetprivCandidates(t)
	t.Setenv("PATH", t.TempDir())

	if got := resolveSetpriv(); got != "" {
		t.Fatalf("no setpriv anywhere: resolveSetpriv() = %q, want empty", got)
	}
}

// TestResolveSetprivUsesAbsolutePathHit: an unusual layout that only puts
// setpriv on PATH is still usable, as long as the hit is an absolute path to an
// executable file.
func TestResolveSetprivUsesAbsolutePathHit(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "setpriv")
	writeExec(t, fake, 0o755)
	withSetprivCandidates(t)
	t.Setenv("PATH", dir)

	if got := resolveSetpriv(); got != fake {
		t.Fatalf("PATH fallback: resolveSetpriv() = %q, want %q", got, fake)
	}
}

// TestResolveSetprivRejectsBusyboxApplet: Alpine's base image has
// /bin/setpriv -> /bin/busybox, whose setpriv rejects --reuid. Treating it as
// the helper would turn every site save into "unrecognized option"; it must
// resolve to nothing so the caller keeps its fallback.
func TestResolveSetprivRejectsBusyboxApplet(t *testing.T) {
	dir := t.TempDir()
	busybox := filepath.Join(dir, "busybox")
	writeExec(t, busybox, 0o755)
	applet := filepath.Join(dir, "bin", "setpriv")
	if err := os.MkdirAll(filepath.Dir(applet), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(busybox, applet); err != nil {
		t.Fatal(err)
	}
	withSetprivCandidates(t, applet)
	t.Setenv("PATH", t.TempDir())

	if got := resolveSetpriv(); got != "" {
		t.Fatalf("busybox applet: resolveSetpriv() = %q, want empty", got)
	}
}

// TestResolveSetprivAcceptsSymlinkToRealBinary: a symlink is only rejected
// when it resolves to busybox; a distro's own /bin -> /usr/bin style link to
// util-linux is still usable.
func TestResolveSetprivAcceptsSymlinkToRealBinary(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "util-linux", "setpriv")
	writeExec(t, real, 0o755)
	link := filepath.Join(dir, "bin", "setpriv")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	withSetprivCandidates(t, link)

	if got := resolveSetpriv(); got != link {
		t.Fatalf("symlink to util-linux: resolveSetpriv() = %q, want %q", got, link)
	}
}

// TestAsServiceReturnsExistingSetpriv: whatever layout the host has, the bin
// asService hands to the runner is a path that exists and is executable.
func TestAsServiceReturnsExistingSetpriv(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "setpriv")
	writeExec(t, fake, 0o755)
	withSetprivCandidates(t, fake)

	m, _, _ := newTestSite(t)
	m.lookupUser = func(name string) (*user.User, error) {
		return &user.User{Uid: "1001", Gid: "1001", Username: name}, nil
	}
	bin, argv := m.asService(nginxTarget{bin: "nginx", user: "saopanel"}, []string{"-t"})
	if bin != fake {
		t.Fatalf("asService bin = %q, want %q", bin, fake)
	}
	if !isExecutableFile(bin) {
		t.Fatalf("asService returned a path that is not an executable file: %q", bin)
	}
	if len(argv) != 11 || argv[0] != "--reuid=1001" || argv[1] != "--regid=1001" || argv[9] != "nginx" || argv[10] != "-t" {
		t.Fatalf("asService argv = %v", argv)
	}
}

// TestAsServiceWithoutSetprivRunsAsSelf: the fallback keeps the original argv
// and runs nginx as the agent's own account.
func TestAsServiceWithoutSetprivRunsAsSelf(t *testing.T) {
	withSetprivCandidates(t)
	t.Setenv("PATH", t.TempDir())

	m, _, _ := newTestSite(t)
	m.lookupUser = func(name string) (*user.User, error) {
		return &user.User{Uid: "1001", Gid: "1001", Username: name}, nil
	}
	bin, argv := m.asService(nginxTarget{bin: "nginx", user: "saopanel"}, []string{"-t"})
	if bin != "nginx" {
		t.Fatalf("asService bin = %q, want nginx", bin)
	}
	if len(argv) != 1 || argv[0] != "-t" {
		t.Fatalf("asService argv = %v, want [-t]", argv)
	}
}
