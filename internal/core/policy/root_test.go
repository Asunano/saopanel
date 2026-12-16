package policy

// P9-5: the administrator file manager is a full-root capability. These cases
// pin the difference from the allowlist policy: no floor, no dot rule and no
// read-only group, but still an absolute path, no NUL and a resolved symlink.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newRootPolicy(t *testing.T) *Policy {
	t.Helper()
	dataDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("eval tempdir: %v", err)
	}
	return New(Options{DataDir: dataDir, FullRoot: true})
}

func TestRootPolicyAllowsEveryAbsolutePath(t *testing.T) {
	p := newRootPolicy(t)
	if !p.FullRoot() {
		t.Fatal("FullRoot() = false")
	}
	paths := []string{
		"/", "/etc", "/etc/shadow", "/root", "/root/.ssh/id_rsa",
		"/opt/saopanel/state/secrets", "/var/lib", "/proc/self/mountinfo",
		"/tmp/does-not-exist-yet/deeper/file",
	}
	for _, path := range paths {
		for _, want := range []Mode{ModeRead, ModeWrite} {
			d := p.Decide(path, want)
			if !d.Allowed {
				t.Fatalf("root policy denied %s (%s): %s", path, want, d.Reason)
			}
			if d.Zone != ZoneRoot || d.Root != "/" || d.Granted != ModeWrite {
				t.Fatalf("%s -> zone=%s root=%s granted=%s", path, d.Zone, d.Root, d.Granted)
			}
		}
	}
}

func TestRootPolicyRejectsMalformedPaths(t *testing.T) {
	p := newRootPolicy(t)
	cases := []struct {
		path   string
		reason string
	}{
		{"", ReasonInvalidPath},
		{"etc/passwd", ReasonNotAbsolute},
		{"relative", ReasonNotAbsolute},
		{"/etc/pass\x00wd", ReasonInvalidPath},
	}
	for _, tc := range cases {
		d := p.Decide(tc.path, ModeRead)
		if d.Allowed || d.Reason != tc.reason {
			t.Fatalf("%q -> allowed=%v reason=%s, want %s", tc.path, d.Allowed, d.Reason, tc.reason)
		}
	}
}

func TestRootPolicyCleansDotDotInsideRoot(t *testing.T) {
	p := newRootPolicy(t)
	d := p.Decide("/etc/../root/./x", ModeWrite)
	if !d.Allowed {
		t.Fatalf("denied: %s", d.Reason)
	}
	if d.Path != "/root/x" {
		t.Fatalf("path = %q, want /root/x", d.Path)
	}
}

func TestRootPolicyResolvesSymlinksBeforeReturning(t *testing.T) {
	p := newRootPolicy(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	for _, want := range []Mode{ModeRead, ModeWrite} {
		d := p.Decide(link, want)
		if !d.Allowed {
			t.Fatalf("symlink denied (%s): %s", want, d.Reason)
		}
		if d.Path != target {
			t.Fatalf("symlink path = %q, want resolved %q", d.Path, target)
		}
	}
}

func TestRootPolicyRejectsSymlinkLoop(t *testing.T) {
	p := newRootPolicy(t)
	dir := t.TempDir()
	loop := filepath.Join(dir, "loop")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	d := p.Decide(loop, ModeRead)
	if d.Allowed || d.Reason != ReasonUnresolvable {
		t.Fatalf("loop -> allowed=%v reason=%s", d.Allowed, d.Reason)
	}
}

func TestRootPolicyResolvesMissingSuffixThroughExistingAncestor(t *testing.T) {
	p := newRootPolicy(t)
	dir := t.TempDir()
	missing := filepath.Join(dir, "new", "deep", "file.txt")
	d := p.DecideCreate(missing, ModeWrite)
	if !d.Allowed {
		t.Fatalf("create under existing ancestor denied: %s", d.Reason)
	}
	if !strings.HasSuffix(d.Path, filepath.Join("new", "deep", "file.txt")) {
		t.Fatalf("path = %q", d.Path)
	}
}

func TestRootZoneRoots(t *testing.T) {
	p := newRootPolicy(t)
	roots := p.Roots(ZoneRoot)
	if len(roots) != 1 || roots[0] != "/" {
		t.Fatalf("root zone roots = %v, want [/]", roots)
	}
}

func TestRootPolicyIsOptIn(t *testing.T) {
	dataDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := New(Options{DataDir: dataDir})
	if p.FullRoot() {
		t.Fatal("FullRoot() = true without Options.FullRoot")
	}
	if d := p.Decide("/etc/passwd", ModeRead); d.Allowed {
		t.Fatalf("allowlist policy allowed /etc/passwd: %+v", d)
	}
	if roots := p.Roots(ZoneRoot); len(roots) != 0 {
		t.Fatalf("root zone roots on allowlist policy = %v", roots)
	}
}
