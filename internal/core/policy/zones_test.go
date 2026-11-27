package policy

// The built-in allowlist is data, and data drifts: an entry for a directory
// nobody creates reads like a harmless line while it hands out a writable root.
// These tests pin the two entries that had drifted from the code that runs.

import (
	"os"
	"path/filepath"
	"testing"
)

func managedRootsNamed(t *testing.T, p *Policy) map[string]bool {
	t.Helper()
	roots := p.Roots(ZoneManaged)
	if len(roots) == 0 {
		t.Fatal("managed ring is empty")
	}
	out := make(map[string]bool, len(roots))
	for _, r := range roots {
		out[r] = true
	}
	return out
}

// TestUnusedAppRootIsNotGranted: /opt/saopanel/apps was in the allowlist while
// every installed app lives under <data>/apps. Nothing created it, so the entry
// only widened the write surface for the file tools.
func TestUnusedAppRootIsNotGranted(t *testing.T) {
	p := New(Options{DataDir: t.TempDir()})
	if managedRootsNamed(t, p)["/opt/saopanel/apps"] {
		t.Fatal("/opt/saopanel/apps is still a writable managed root")
	}
}

// TestSiteTrashIsTheGrantedTrash: the agent archives a deleted site's
// configuration under <data>/site-trash (internal/agentcore/site.go), so that is
// the directory the allowlist has to name. The old <data>/trash spelling must
// not stay granted: a grant for a directory that never exists turns a typo into
// something that looks supported.
func TestSiteTrashIsTheGrantedTrash(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("eval tempdir: %v", err)
	}
	p := New(Options{DataDir: dir})
	roots := managedRootsNamed(t, p)

	if !roots[filepath.Join(dir, "site-trash")] {
		t.Fatalf("site-trash is not a managed root: %v", roots)
	}
	if roots[filepath.Join(dir, "trash")] {
		t.Fatal("the old trash path is still granted")
	}
}

func TestSiteTrashConfigIsWritable(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("eval tempdir: %v", err)
	}
	p := New(Options{DataDir: dir})

	write := func(rel string) string {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("server {}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	if d := p.Decide(write("site-trash/blog.1700000000.conf"), ModeWrite); !d.Allowed || d.Zone != ZoneManaged {
		t.Fatalf("site-trash must be managed rw: allowed=%v zone=%s reason=%s", d.Allowed, d.Zone, d.Reason)
	}
	if d := p.Decide(write("trash/blog.1700000000.conf"), ModeWrite); d.Allowed {
		t.Fatalf("the old trash path must not be writable: zone=%s", d.Zone)
	}
}
