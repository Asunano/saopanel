package policy

import (
	"reflect"
	"strings"
	"testing"
)

func testPolicy() *Policy { return New(Options{DataDir: "/var/lib/saopanel"}) }

// TestExpandPlaceholders: a module names a ring, policy says where it is now.
func TestExpandPlaceholders(t *testing.T) {
	p := testPolicy()
	got, err := p.ExpandRoots([]string{PlaceholderManaged, PlaceholderWorkspace})
	if err != nil {
		t.Fatalf("ExpandRoots: %v", err)
	}
	want := append(append([]string{}, p.Roots(ZoneManaged)...), p.Roots(ZoneWorkspace)...)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expanded = %v, want %v", got, want)
	}
	for _, r := range got {
		if !strings.HasPrefix(r, "/") {
			t.Fatalf("root %q is not absolute", r)
		}
	}
}

// TestExpandFollowsGrants: the expansion is the live allowlist, not the
// shipped one.
func TestExpandFollowsGrants(t *testing.T) {
	p := testPolicy()
	before, _ := p.ExpandRoots([]string{PlaceholderManaged})
	if err := p.AddGrant(Grant{
		Path: "/srv/extra", Mode: "rw", Zone: string(ZoneManaged), Source: "user",
	}); err != nil {
		t.Fatalf("AddGrant: %v", err)
	}
	after, _ := p.ExpandRoots([]string{PlaceholderManaged})
	if len(after) != len(before)+1 {
		t.Fatalf("expansion did not follow the grant: %d -> %d", len(before), len(after))
	}
	if !containsRoot(after, "/srv/extra") {
		t.Fatalf("/srv/extra missing from %v", after)
	}
}

// TestExpandUnknownPlaceholderFails: fail loud, never skip.
func TestExpandUnknownPlaceholderFails(t *testing.T) {
	if _, err := testPolicy().ExpandRoots([]string{"$managde"}); err == nil {
		t.Fatal("unknown placeholder must be an error")
	}
	if _, err := testPolicy().ExpandRoots([]string{"relative/path"}); err == nil {
		t.Fatal("a relative root must be an error")
	}
}

// TestExpandKeepsAbsolutePassthroughAndDedupes.
func TestExpandKeepsAbsolutePassthroughAndDedupes(t *testing.T) {
	got, err := testPolicy().ExpandRoots([]string{"/opt/fixed", "/opt/fixed/", "/opt/fixed"})
	if err != nil {
		t.Fatalf("ExpandRoots: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"/opt/fixed"}) {
		t.Fatalf("got %v, want one cleaned entry", got)
	}
}

// TestWithinRootIsComponentWise: /var/wwwx is not inside /var/www, and no
// amount of ../ makes it so.
func TestWithinRootIsComponentWise(t *testing.T) {
	cases := []struct {
		p, root string
		want    bool
	}{
		{"/var/www", "/var/www", true},
		{"/var/www/a/b", "/var/www", true},
		{"/var/wwwx/a", "/var/www", false},
		{"/var/www/../etc/passwd", "/var/www", false},
		{"/etc/passwd", "/var/www", false},
		{"/var/www/../../etc", "/var/www", false},
		{"relative", "/var/www", false},
	}
	for _, tc := range cases {
		if got := WithinRoot(tc.p, tc.root); got != tc.want {
			t.Fatalf("WithinRoot(%q, %q) = %v, want %v", tc.p, tc.root, got, tc.want)
		}
	}
}

func containsRoot(roots []string, want string) bool {
	for _, r := range roots {
		if r == want {
			return true
		}
	}
	return false
}
