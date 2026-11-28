package paths

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSlotsCoverTheLayout: every slot sits under the root, names are unique, and
// the table is not empty. The document lists the same names; a slot that exists
// only in one of them is a tree nobody creates or a directory nobody documents.
func TestSlotsCoverTheLayout(t *testing.T) {
	l := Under("/tmp/saopanel-slots")
	seen := map[string]bool{}
	for _, s := range l.Slots() {
		if seen[s.Name] {
			t.Fatalf("duplicate slot %q", s.Name)
		}
		seen[s.Name] = true
		if rel, err := filepath.Rel(l.Root(), s.Path); err != nil || rel == ".." {
			t.Fatalf("slot %s = %q is outside the root", s.Name, s.Path)
		}
		if s.Mode.Perm() == 0 {
			t.Fatalf("slot %s has no mode", s.Name)
		}
	}
	for _, want := range []string{"bin", "etc", "etc/agent", "apps", "data", "state", "www", "log"} {
		if !seen[want] {
			t.Fatalf("slot %q is missing from the table", want)
		}
	}
}

// TestDriftReportsMissingSlots: on an empty tree every documented directory is a
// drift. This is what `saopanel paths --check` is for.
func TestDriftReportsMissingSlots(t *testing.T) {
	l := Under(filepath.Join(t.TempDir(), "empty"))
	drift := l.Drift()
	if len(drift) != len(l.Slots()) {
		t.Fatalf("drift = %d, want one per slot (%d)", len(drift), len(l.Slots()))
	}
	for _, d := range drift {
		if d.Problem != "missing" {
			t.Fatalf("%s: problem = %q, want missing", d.Path, d.Problem)
		}
	}
}

// TestDriftReportsAModeThatChanged: an existing slot with the wrong mode is the
// drift a hand-edited tree produces.
func TestDriftReportsAModeThatChanged(t *testing.T) {
	root := t.TempDir()
	l := Under(root)
	for _, s := range l.Slots() {
		if err := os.MkdirAll(s.Path, s.Mode.Perm()); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(l.State(), 0o755); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, d := range l.Drift() {
		if d.Path == l.State() {
			found = true
			if d.Problem == "missing" {
				t.Fatalf("state reported missing: %+v", d)
			}
		}
	}
	if !found {
		t.Fatal("a state/ with the wrong mode was not reported")
	}
}

// TestOnDiskVersion: absent is not an error, a number is read, junk is an error.
func TestOnDiskVersion(t *testing.T) {
	l := Under(t.TempDir())
	if _, ok, err := l.OnDiskVersion(); ok || err != nil {
		t.Fatalf("absent .layout: ok=%v err=%v", ok, err)
	}
	if err := os.WriteFile(l.LayoutFile(), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := l.OnDiskVersion(); !ok || err != nil || v != LayoutVersion {
		t.Fatalf("v=%d ok=%v err=%v", v, ok, err)
	}
	if err := os.WriteFile(l.LayoutFile(), []byte("not a number\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.OnDiskVersion(); err == nil {
		t.Fatal("junk .layout was accepted")
	}
}
