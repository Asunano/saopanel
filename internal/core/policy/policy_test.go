package policy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fixture prepares a policy whose workspace root is a temp dir, plus a few
// decoys (symlinks, dot dirs) used by the bypass table.
type fixture struct {
	policy *Policy
	ws     string
	// sibling is "<ws>2": a path that shares the string prefix of the grant but
	// not its components. It must stay outside the allowlist.
	sibling string
	// dataDir is the layout root the managed ring is derived from.
	dataDir string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("eval tempdir: %v", err)
	}
	dataDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("eval tempdir: %v", err)
	}

	sibling := ws + "2"
	if err := os.MkdirAll(sibling, 0o755); err != nil {
		t.Fatalf("mkdir sibling: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(sibling) })

	p := New(Options{
		DataDir: dataDir,
		Extra: []Grant{
			{Path: ws, Mode: "rw", Zone: string(ZoneWorkspace), Source: "test"},
		},
	})
	return &fixture{policy: p, ws: ws, sibling: sibling, dataDir: dataDir}
}

func (f *fixture) mkdir(t *testing.T, rel string) string {
	t.Helper()
	dir := filepath.Join(f.ws, rel)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	return dir
}

func (f *fixture) write(t *testing.T, rel string, body string) string {
	t.Helper()
	path := filepath.Join(f.ws, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir parent: %v", err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

// decoys creates the symlink and dot-entry traps the bypass table refers to.
func (f *fixture) decoys(t *testing.T) {
	t.Helper()
	if err := os.Symlink("/etc", filepath.Join(f.ws, "linkdir")); err != nil {
		t.Fatalf("symlink dir: %v", err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(f.ws, "leafpasswd")); err != nil {
		t.Fatalf("symlink leaf: %v", err)
	}
	f.mkdir(t, ".ssh")
}

type policyCase struct {
	name   string
	path   string
	want   Mode
	reason string
}

// TestPolicyBypassSet is the escape suite required by 05 §3 M0-2. Every case
// must be rejected, with the reason asserted so a silent "denied for the wrong
// reason" cannot pass. The table is split in two so neither helper reads like a
// wall of literals.
func TestPolicyBypassSet(t *testing.T) {
	f := newFixture(t)
	f.decoys(t)
	for _, tc := range f.escapeCases() {
		f.mustDeny(t, tc)
	}
	for _, tc := range f.linkCases() {
		f.mustDeny(t, tc)
	}
}

func (f *fixture) escapeCases() []policyCase {
	return []policyCase{
		{
			name:   "dotdot",
			path:   filepath.Join(f.ws, strings.Repeat("../", 12), "etc/shadow"),
			want:   ModeRead,
			reason: ReasonNonGrantable,
		},
		{
			name:   "proc_self_root",
			path:   "/proc/self/root/etc/shadow",
			want:   ModeRead,
			reason: ReasonNonGrantable,
		},
		{
			name:   "case_fold",
			path:   "/ETC/shadow",
			want:   ModeRead,
			reason: ReasonUnresolvable,
		},
		{
			name:   "url_encoded",
			path:   f.ws + "/%2e%2e%2f%2e%2e%2fetc/shadow",
			want:   ModeRead,
			reason: ReasonUnresolvable,
		},
		{
			name:   "unicode_homoglyph",
			path:   "/\u0435tc/shadow", // Cyrillic "е"
			want:   ModeRead,
			reason: ReasonUnresolvable,
		},
		{
			name:   "absolute_escape",
			path:   "/etc/passwd",
			want:   ModeRead,
			reason: ReasonSystemNotRead,
		},
		{
			name:   "prefix_trap",
			path:   f.sibling + "/file",
			want:   ModeRead,
			reason: ReasonOutsideZones,
		},
	}
}

func (f *fixture) linkCases() []policyCase {
	return []policyCase{
		{
			name:   "symlink_parent",
			path:   filepath.Join(f.ws, "linkdir", "passwd"),
			want:   ModeRead,
			reason: ReasonSystemNotRead,
		},
		{
			name:   "symlink_leaf_write",
			path:   filepath.Join(f.ws, "leafpasswd"),
			want:   ModeWrite,
			reason: ReasonSymlinkLeaf,
		},
		{
			name:   "symlink_leaf_read_escape",
			path:   filepath.Join(f.ws, "leafpasswd"),
			want:   ModeRead,
			reason: ReasonSystemNotRead,
		},
		{
			name:   "dot_entry",
			path:   filepath.Join(f.ws, ".ssh", "authorized_keys"),
			want:   ModeRead,
			reason: ReasonDotEntry,
		},
	}
}

func (f *fixture) mustDeny(t *testing.T, tc policyCase) {
	t.Helper()
	t.Run(tc.name, func(t *testing.T) {
		d := f.policy.Decide(tc.path, tc.want)
		if d.Allowed {
			t.Fatalf("%s must be denied, got allowed (path=%s zone=%s)", tc.name, d.Path, d.Zone)
		}
		if d.Reason != tc.reason {
			t.Fatalf("%s denied for %q, want %q (path=%s)", tc.name, d.Reason, tc.reason, d.Path)
		}
		if err := f.policy.Allow(tc.path, tc.want); err == nil {
			t.Fatalf("%s: Allow() must fail", tc.name)
		}
	})
}

func TestPolicyAllowsInsideGrant(t *testing.T) {
	f := newFixture(t)
	path := f.write(t, "app.conf", "listen 80;")

	d := f.policy.Decide(path, ModeWrite)
	if !d.Allowed {
		t.Fatalf("own workspace file must be writable, denied: %s", d.Reason)
	}
	if d.Zone != ZoneWorkspace || d.Granted != ModeWrite {
		t.Fatalf("zone=%s granted=%s", d.Zone, d.Granted)
	}
}

func TestPolicyManagedZoneIsWritable(t *testing.T) {
	f := newFixture(t)
	dir := filepath.Join(f.dataDir, "state", "site-conf")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "example.com.conf")
	if err := os.WriteFile(path, []byte("server{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	d := f.policy.Decide(path, ModeWrite)
	if !d.Allowed || d.Zone != ZoneManaged {
		t.Fatalf("managed zone must be rw: allowed=%v zone=%s reason=%s", d.Allowed, d.Zone, d.Reason)
	}
}

func TestPolicyWorkspaceDefaultsToReadOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := New(Options{Extra: []Grant{{Path: dir, Mode: "ro", Zone: string(ZoneWorkspace)}}})

	if d := p.Decide(path, ModeRead); !d.Allowed {
		t.Fatalf("ro grant must allow read: %s", d.Reason)
	}
	d := p.Decide(path, ModeWrite)
	if d.Allowed || d.Reason != ReasonReadOnly {
		t.Fatalf("ro grant must deny write: allowed=%v reason=%s", d.Allowed, d.Reason)
	}
}

func TestPolicySystemReadOnlyGroup(t *testing.T) {
	p := New(Options{})

	if d := p.Decide("/etc/os-release", ModeRead); !d.Allowed {
		t.Fatalf("/etc/os-release must be readable: %s", d.Reason)
	}
	// /etc/os-release is a symlink into /usr on most distros: writes are
	// refused at the symlink leaf, which is stricter than the zone check.
	if d := p.Decide("/proc/meminfo", ModeWrite); d.Allowed || d.Reason != ReasonReadOnly {
		t.Fatalf("/proc/meminfo must never be writable: allowed=%v reason=%s", d.Allowed, d.Reason)
	}
	if d := p.Decide("/etc/os-release", ModeWrite); d.Allowed {
		t.Fatalf("/etc/os-release must never be writable: %s", d.Reason)
	}
	if d := p.Decide("/proc/meminfo", ModeRead); !d.Allowed {
		t.Fatalf("/proc/meminfo must be readable: %s", d.Reason)
	}
	if d := p.Decide("/etc/passwd", ModeRead); d.Allowed {
		t.Fatalf("/etc/passwd is not in the read-only group: %s", d.Reason)
	}
}

func TestPolicyFloorBeatsGrants(t *testing.T) {
	p := New(Options{Extra: []Grant{{Path: "/etc", Mode: "rw", Zone: string(ZoneSystem)}}})

	d := p.Decide("/etc/shadow", ModeRead)
	if d.Allowed || d.Reason != ReasonNonGrantable {
		t.Fatalf("floor must win over a grant: allowed=%v reason=%s", d.Allowed, d.Reason)
	}
}

func TestPolicyRequiresAbsolutePath(t *testing.T) {
	p := New(Options{})
	if d := p.Decide("relative/path", ModeRead); d.Allowed || d.Reason != ReasonNotAbsolute {
		t.Fatalf("relative path must be rejected: allowed=%v reason=%s", d.Allowed, d.Reason)
	}
}

// A ".." component is rejected on the lexical name, before Clean can fold it
// into a different (possibly allowlisted) path. Regression for the acceptance
// run where /var/www/m1b/../etc/evil.txt Cleaned into /var/www/etc/evil.txt
// and was written inside the zone.
func TestPolicyRejectsDotDotComponent(t *testing.T) {
	f := newFixture(t)
	cases := []struct {
		path string
		want Mode
	}{
		{f.ws + "/../etc/evil.txt", ModeWrite},
		{f.ws + "/sub/../../elsewhere/x.txt", ModeWrite},
		{f.ws + "/../" + filepath.Base(f.dataDir) + "/x", ModeRead},
		{f.ws + "/link/../read.txt", ModeRead},
	}
	for _, c := range cases {
		for _, decide := range []func(string, Mode) Decision{
			f.policy.Decide, f.policy.DecideCreate,
		} {
			d := decide(c.path, c.want)
			if d.Allowed || d.Reason != ReasonInvalidPath {
				t.Errorf("%s (%s): allowed=%v reason=%s, want invalid_path",
					c.path, c.want, d.Allowed, d.Reason)
			}
		}
	}
	// A clean path without ".." still resolves normally.
	if d := f.policy.Decide(f.ws+"/ok.txt", ModeWrite); !d.Allowed {
		t.Errorf("clean sibling path must stay allowed: reason=%s", d.Reason)
	}
}

func TestPolicyGrantExpiry(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := New(Options{
		Now: func() time.Time { return time.Unix(2000, 0) },
		Extra: []Grant{{
			Path: dir, Mode: "rw", Zone: string(ZoneWorkspace), Source: "grant",
			Expires: time.Unix(1000, 0).Unix(),
		}},
	})
	d := p.Decide(path, ModeWrite)
	if d.Allowed {
		t.Fatal("expired grant must not authorise")
	}
}

func TestPolicyDecideDoesNotMutateInput(t *testing.T) {
	f := newFixture(t)
	raw := f.ws + "//sub/./file.txt"
	f.mkdir(t, "sub")
	d := f.policy.Decide(raw, ModeRead)
	if d.Path != filepath.Join(f.ws, "sub", "file.txt") {
		t.Fatalf("path = %q, want cleaned path", d.Path)
	}
}

// TestNoWritesToDeployOrUnits is the permission boundary of 05 §M0-6b: the
// panel's write allowlist must never cover a deploy directory or a systemd
// unit. A panel that can rewrite saopanel.service (or the installer next to
// it) can turn itself into root on the next restart.
func TestNoWritesToDeployOrUnits(t *testing.T) {
	p := New(Options{})
	for _, path := range []string{
		"/etc/systemd/system/saopanel.service",
		"/etc/systemd/system/multi-user.target.wants/saopanel.service",
		"/opt/saopanel/deploy/install.sh",
		"/opt/saopanel/deploy",
	} {
		if d := p.Decide(path, ModeWrite); d.Allowed {
			t.Fatalf("%s must not be writable (root=%s, reason=%s)", path, d.Root, d.Reason)
		}
	}
	for _, r := range p.rules {
		if r.mode != ModeWrite {
			continue
		}
		if strings.Contains(r.root, "deploy") || strings.HasSuffix(r.root, ".service") {
			t.Fatalf("write rule covers %s", r.root)
		}
	}
}
