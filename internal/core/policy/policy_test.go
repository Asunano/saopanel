package policy

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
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
	// dataDir is a managed root.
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

// TestPolicyBypassSet is the 8-case escape suite required by 05 §3 M0-2.
// Every case must be rejected, with the reason asserted so a silent
// "denied for the wrong reason" cannot pass.
func TestPolicyBypassSet(t *testing.T) {
	f := newFixture(t)

	// symlink decoys
	if err := os.Symlink("/etc", filepath.Join(f.ws, "linkdir")); err != nil {
		t.Fatalf("symlink dir: %v", err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(f.ws, "leafpasswd")); err != nil {
		t.Fatalf("symlink leaf: %v", err)
	}
	f.mkdir(t, ".ssh")

	cases := []struct {
		name   string
		path   string
		want   Mode
		reason string
	}{
		{
			name:   "dotdot",
			path:   filepath.Join(f.ws, strings.Repeat("../", 12), "etc/shadow"),
			want:   ModeRead,
			reason: ReasonNonGrantable,
		},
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
			name:   "dot_entry",
			path:   filepath.Join(f.ws, ".ssh", "authorized_keys"),
			want:   ModeRead,
			reason: ReasonDotEntry,
		},
		{
			name:   "prefix_trap",
			path:   f.sibling + "/file",
			want:   ModeRead,
			reason: ReasonOutsideZones,
		},
	}

	for _, tc := range cases {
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
}

// TestPolicyBindMount covers the 8th bypass case: a bind mount inside a zone
// root hides a foreign tree behind an ordinary-looking path. Skipped when the
// environment cannot mount (no CAP_SYS_ADMIN).
func TestPolicyBindMount(t *testing.T) {
	f := newFixture(t)
	mnt := f.mkdir(t, "mnt")

	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := syscall.Mount(outside, mnt, "none", syscall.MS_BIND, "")
	if err != nil {
		t.Skipf("bind mount unavailable in this environment: %v", err)
	}
	defer func() {
		if err := syscall.Unmount(mnt, syscall.MNT_DETACH); err != nil {
			t.Logf("unmount %s: %v", mnt, err)
		}
	}()

	if err := f.policy.ReloadMounts(); err != nil {
		t.Skipf("mountinfo unavailable: %v", err)
	}

	d := f.policy.Decide(filepath.Join(mnt, "secret"), ModeRead)
	if d.Allowed {
		t.Fatalf("bind mount must be denied, got allowed (zone=%s)", d.Zone)
	}
	if d.Reason != ReasonNestedMount {
		t.Fatalf("reason = %q, want %q", d.Reason, ReasonNestedMount)
	}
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
	dir := filepath.Join(f.dataDir, "site-conf")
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

func TestPolicyOpenRefusesSymlinkEscape(t *testing.T) {
	f := newFixture(t)
	link := filepath.Join(f.ws, "link.conf")
	if err := os.Symlink("/etc/passwd", link); err != nil {
		t.Fatal(err)
	}
	if _, err := f.policy.Open(link, ModeRead); err == nil {
		t.Fatal("Open must refuse a symlink pointing outside the zone")
	}
	if _, err := f.policy.Open(link, ModeWrite); err == nil {
		t.Fatal("Open must refuse writing through a symlink leaf")
	}

	ok := f.write(t, "real.conf", "ok")
	file, err := f.policy.Open(ok, ModeRead)
	if err != nil {
		t.Fatalf("Open real file: %v", err)
	}
	file.Close()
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

// TestPolicyMountInfoCache pins the 1s cache of 01 §7.3 with an injected
// mountinfo file and an injected clock, so the test never touches /proc.
func TestPolicyMountInfoCache(t *testing.T) {
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mnt := filepath.Join(ws, "mnt")
	if err := os.MkdirAll(mnt, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(mnt, "secret")

	info := filepath.Join(t.TempDir(), "mountinfo")
	writeTable := func(points ...string) {
		t.Helper()
		var b strings.Builder
		b.WriteString("36 35 0:32 / / rw,relatime - ext4 /dev/sda1 rw\n")
		for i, mp := range points {
			fmt.Fprintf(&b, "%d 36 0:3%d / %s rw,relatime - ext4 /dev/sdb%d rw\n", 40+i, i, mp, i)
		}
		if err := os.WriteFile(info, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeTable() // no nested mount yet

	now := time.Unix(1_700_000_000, 0)
	clock := func() time.Time { return now }
	p := New(Options{
		DataDir:   t.TempDir(),
		MountInfo: info,
		MountTTL:  time.Second,
		Now:       clock,
		Extra:     []Grant{{Path: ws, Mode: "rw", Zone: string(ZoneWorkspace), Source: "test"}},
	})

	if d := p.Decide(target, ModeRead); !d.Allowed {
		t.Fatalf("no mount yet, path must be allowed: %s", d.Reason)
	}

	// A mount appears under the granted root. Within the TTL the cached table
	// is still served, so the decision does not change — that is the cache.
	writeTable(mnt)
	now = now.Add(500 * time.Millisecond)
	if d := p.Decide(target, ModeRead); !d.Allowed {
		t.Fatalf("within ttl the cached table must be used, got denied: %s", d.Reason)
	}

	// Past the TTL the table is re-read and the nested mount is refused.
	now = now.Add(600 * time.Millisecond)
	d := p.Decide(target, ModeRead)
	if d.Allowed || d.Reason != ReasonNestedMount {
		t.Fatalf("after ttl: allowed=%v reason=%q, want %q", d.Allowed, d.Reason, ReasonNestedMount)
	}

	// ReloadMounts bypasses the TTL: an unmount is visible immediately, not
	// one second later.
	writeTable()
	if err := p.ReloadMounts(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if d := p.Decide(target, ModeRead); !d.Allowed {
		t.Fatalf("after reload the path must be allowed again: %s", d.Reason)
	}
}

// TestPolicySymlinkLeafReadEscape covers the shape <ws>/leaf -> /etc/shadow:
// a symlink leaf inside a granted tree whose target is on the non-grantable
// floor. Reads must be denied even though the allowlisted *name* sits inside a
// granted root, and the reason must be the floor, not a generic denial.
//
// The whole test lives in t.TempDir(): no test may create or write /data, /etc
// or /var on the machine running it (review rule for M0-4).
func TestPolicySymlinkLeafReadEscape(t *testing.T) {
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	leaf := filepath.Join(ws, "leaf")
	if err := os.Symlink("/etc/shadow", leaf); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}

	p := New(Options{
		DataDir: t.TempDir(),
		Extra:   []Grant{{Path: ws, Mode: "rw", Zone: string(ZoneWorkspace), Source: "test"}},
	})

	d := p.Decide(leaf, ModeRead)
	if d.Allowed {
		t.Fatalf("%s must not be readable: resolved=%s zone=%s", leaf, d.Path, d.Zone)
	}
	if d.Reason != ReasonNonGrantable {
		t.Fatalf("reason = %q, want %q (resolved=%s)", d.Reason, ReasonNonGrantable, d.Path)
	}
	if _, err := p.Open(leaf, ModeRead); err == nil {
		t.Fatalf("Open(%s) must fail, symlink leaf reaches the floor", leaf)
	}
	if d := p.Decide(leaf, ModeWrite); d.Allowed {
		t.Fatalf("write through %s must be denied too", leaf)
	}
}

// TestPolicyMountInfoUnavailable pins the failure contract: writes fail closed
// with mountinfo_unavailable, reads keep working on the last good snapshot, and
// the failure reaches the audit sink exactly once per throttle window.
func TestPolicyMountInfoUnavailable(t *testing.T) {
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(ws, "app.conf")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	var alerts int
	p := New(Options{
		DataDir:   t.TempDir(),
		MountInfo: filepath.Join(t.TempDir(), "no-such-mountinfo"),
		Now:       func() time.Time { return time.Unix(1_700_000_000, 0) },
		Alert:     func(error) { alerts++ },
		Extra:     []Grant{{Path: ws, Mode: "rw", Zone: string(ZoneWorkspace), Source: "test"}},
	})

	if d := p.Decide(file, ModeWrite); d.Allowed || d.Reason != ReasonMountInfoUnavailable {
		t.Fatalf("write must fail closed: allowed=%v reason=%q", d.Allowed, d.Reason)
	}
	if err := p.Allow(file, ModeWrite); err == nil {
		t.Fatal("Allow(write) must fail when the mount table is unreadable")
	}
	if d := p.Decide(file, ModeRead); !d.Allowed {
		t.Fatalf("read must survive on the stale snapshot: %s", d.Reason)
	}
	if alerts != 1 {
		t.Fatalf("audit alerts = %d, want 1 (throttled)", alerts)
	}
}
