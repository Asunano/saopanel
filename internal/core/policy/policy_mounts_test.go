package policy

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func evalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("eval tempdir: %v", err)
	}
	return dir
}

// TestPolicyBindMount covers the bypass case a pure path check cannot see: a
// bind mount inside a zone root hides a foreign tree behind an ordinary-looking
// path. Skipped when the environment cannot mount (no CAP_SYS_ADMIN).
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

// TestPolicySymlinkLeafReadEscape covers the shape <ws>/leaf -> /etc/shadow:
// a symlink leaf inside a granted tree whose target is on the non-grantable
// floor. Reads must be denied even though the allowlisted *name* sits inside a
// granted root, and the reason must be the floor, not a generic denial.
//
// The whole test lives in t.TempDir(): no test may create or write /data, /etc
// or /var on the machine running it (review rule for M0-4).
func TestPolicySymlinkLeafReadEscape(t *testing.T) {
	ws := evalTempDir(t)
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

// mountFixture pins the 1s cache of 01 §7.3 with an injected mountinfo file and
// an injected clock, so the tests never touch /proc.
type mountFixture struct {
	p      *Policy
	mnt    string
	target string
	table  string
	now    time.Time
}

func newMountFixture(t *testing.T) *mountFixture {
	t.Helper()
	ws := evalTempDir(t)
	m := &mountFixture{
		mnt:    filepath.Join(ws, "mnt"),
		target: filepath.Join(ws, "mnt", "secret"),
		table:  filepath.Join(t.TempDir(), "mountinfo"),
		now:    time.Unix(1_700_000_000, 0),
	}
	if err := os.MkdirAll(m.mnt, 0o755); err != nil {
		t.Fatal(err)
	}
	m.writeTable(t) // no nested mount yet

	m.p = New(Options{
		DataDir:   t.TempDir(),
		MountInfo: m.table,
		MountTTL:  time.Second,
		Now:       func() time.Time { return m.now },
		Extra:     []Grant{{Path: ws, Mode: "rw", Zone: string(ZoneWorkspace), Source: "test"}},
	})
	return m
}

func (m *mountFixture) writeTable(t *testing.T, points ...string) {
	t.Helper()
	body := "36 35 0:32 / / rw,relatime - ext4 /dev/sda1 rw\n"
	for i, mp := range points {
		body += fmt.Sprintf("%d 36 0:3%d / %s rw,relatime - ext4 /dev/sdb%d rw\n", 40+i, i, mp, i)
	}
	if err := os.WriteFile(m.table, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (m *mountFixture) advance(d time.Duration) { m.now = m.now.Add(d) }

func TestPolicyMountInfoCache(t *testing.T) {
	m := newMountFixture(t)
	if d := m.p.Decide(m.target, ModeRead); !d.Allowed {
		t.Fatalf("no mount yet, path must be allowed: %s", d.Reason)
	}

	// A mount appears under the granted root. Within the TTL the cached table
	// is still served, so the decision does not change — that is the cache.
	m.writeTable(t, m.mnt)
	m.advance(500 * time.Millisecond)
	if d := m.p.Decide(m.target, ModeRead); !d.Allowed {
		t.Fatalf("within ttl the cached table must be used, got denied: %s", d.Reason)
	}
}

func TestPolicyMountInfoCacheExpiry(t *testing.T) {
	m := newMountFixture(t)
	if d := m.p.Decide(m.target, ModeRead); !d.Allowed {
		t.Fatalf("no mount yet: %s", d.Reason)
	}

	// Past the TTL the table is re-read and the nested mount is refused.
	m.writeTable(t, m.mnt)
	m.advance(1100 * time.Millisecond)
	if d := m.p.Decide(m.target, ModeRead); d.Allowed || d.Reason != ReasonNestedMount {
		t.Fatalf("after ttl: allowed=%v reason=%q, want %q", d.Allowed, d.Reason, ReasonNestedMount)
	}

	// ReloadMounts bypasses the TTL: an unmount is visible immediately, not
	// one second later.
	m.writeTable(t)
	if err := m.p.ReloadMounts(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if d := m.p.Decide(m.target, ModeRead); !d.Allowed {
		t.Fatalf("after reload the path must be allowed again: %s", d.Reason)
	}
}

// TestPolicyMountInfoUnavailable pins the failure contract: writes fail closed
// with mountinfo_unavailable, reads keep working on the last good snapshot, and
// the failure reaches the audit sink exactly once per throttle window.
func TestPolicyMountInfoUnavailable(t *testing.T) {
	ws := evalTempDir(t)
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
