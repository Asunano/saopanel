package policy

// The built-in allowlist is data, and data drifts: an entry for a directory
// nobody creates reads like a harmless line while it hands out a writable root.
// These tests pin the managed ring to internal/paths — the one package that
// knows the layout — so an entry cannot be spelled by hand again.

import (
	"os"
	"path/filepath"
	"testing"

	"saopanel/internal/paths"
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

// managedRootsFor is the ring the layout rooted at dir must produce.
func managedRootsFor(dir string) map[string]bool {
	l := paths.Under(dir)
	roots := []string{
		l.WWW(),
		l.SiteConf(),
		l.Acme(),
		l.Certs(),
		l.Snapshots(),
		l.SiteTrash(),
		l.Backups(),
		l.Apps(),
		l.Data(),
		l.Log(),
		l.AIAttachments(),
	}
	out := make(map[string]bool, len(roots))
	for _, r := range roots {
		out[r] = true
	}
	return out
}

// TestManagedRootsFollowTheLayout: the managed ring is exactly the layout's
// directories, under whichever root the policy was built for. /www, /var/www
// and /var/log/saopanel used to be granted by hand and outlived the directories
// they named.
func TestManagedRootsFollowTheLayout(t *testing.T) {
	dir := evalTempDir(t)
	got := managedRootsNamed(t, New(Options{DataDir: dir}))
	want := managedRootsFor(dir)

	if len(got) != len(want) {
		t.Fatalf("managed roots = %v, want %v", got, want)
	}
	for root := range want {
		if !got[root] {
			t.Fatalf("missing managed root %q (got %v)", root, got)
		}
	}
	for _, retired := range []string{"/www", "/var/www", "/var/log/saopanel"} {
		if got[retired] {
			t.Fatalf("%s is still granted", retired)
		}
	}
}

// TestSiteTrashIsTheGrantedTrash: the agent archives a deleted site's
// configuration under <root>/state/site-trash (internal/agentcore/site.go), so
// that is the directory the allowlist has to name. The old <root>/trash
// spelling must not stay granted: a grant for a directory that never exists
// turns a typo into something that looks supported.
func TestSiteTrashIsTheGrantedTrash(t *testing.T) {
	dir := evalTempDir(t)
	roots := managedRootsNamed(t, New(Options{DataDir: dir}))

	if !roots[paths.Under(dir).SiteTrash()] {
		t.Fatalf("site-trash is not a managed root: %v", roots)
	}
	if roots[filepath.Join(dir, "trash")] {
		t.Fatal("the old trash path is still granted")
	}
}

func TestSiteTrashConfigIsWritable(t *testing.T) {
	dir := evalTempDir(t)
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

	if d := p.Decide(write(filepath.Join("state", "site-trash", "blog.1700000000.conf")), ModeWrite); !d.Allowed || d.Zone != ZoneManaged {
		t.Fatalf("site-trash must be managed rw: allowed=%v zone=%s reason=%s", d.Allowed, d.Zone, d.Reason)
	}
	if d := p.Decide(write(filepath.Join("trash", "blog.1700000000.conf")), ModeWrite); d.Allowed {
		t.Fatalf("the old trash path must not be writable: zone=%s", d.Zone)
	}
}

// TestAIAttachmentsAreManagedButAIKeyIsNot: chat attachments are written and
// read through files.* (WS-1 roots are $managed), so the attachments directory
// is managed. The sibling master.key is a credential and must stay unreachable.
func TestAIAttachmentsAreManagedButAIKeyIsNot(t *testing.T) {
	dir := evalTempDir(t)
	p := New(Options{DataDir: dir})
	l := paths.Under(dir)

	att := filepath.Join(l.AIAttachments(), "sess_1", "att_1", "original.bin")
	if err := os.MkdirAll(filepath.Dir(att), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(att, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if d := p.Decide(att, ModeWrite); !d.Allowed || d.Zone != ZoneManaged {
		t.Fatalf("attachment path must be managed rw: allowed=%v zone=%s reason=%s", d.Allowed, d.Zone, d.Reason)
	}

	key := l.AIKey()
	if err := os.MkdirAll(filepath.Dir(key), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if d := p.Decide(key, ModeRead); d.Allowed {
		t.Fatalf("state/ai/master.key must stay unreachable: zone=%s reason=%s root=%s", d.Zone, d.Reason, d.Root)
	}
	if d := p.Decide(key, ModeWrite); d.Allowed {
		t.Fatalf("state/ai/master.key must not be writable: zone=%s reason=%s root=%s", d.Zone, d.Reason, d.Root)
	}
}

// TestFloorFollowsTheLayoutRoot: the panel database and the node token are
// protected under whichever root the policy was built for. The old literals
// named /var/lib/saopanel, so a test or a "-data /tmp/p1" panel left its own
// database grantable by anything that could reach it.
func TestFloorFollowsTheLayoutRoot(t *testing.T) {
	dir := evalTempDir(t)
	p := New(Options{
		DataDir: dir,
		Extra:   []Grant{{Path: dir, Mode: "rw", Zone: string(ZoneManaged), Source: "test"}},
	})
	l := paths.Under(dir)
	for _, path := range []string{l.DB(), l.NodeToken()} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
		}
		d := p.Decide(path, ModeWrite)
		if d.Allowed || d.Reason != ReasonNonGrantable {
			t.Fatalf("%s: allowed=%v reason=%s, want %s", path, d.Allowed, d.Reason, ReasonNonGrantable)
		}
	}
}
