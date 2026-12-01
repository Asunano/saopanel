package logs

import "testing"

// A malformed or truncated timestamp must not panic the query. The line is
// kept, because dropping an unparseable line could hide the error a user is
// looking for.
func TestFilterSinceKeepsShortTimestampLines(t *testing.T) {
	lines := []string{
		"2026-12-01 plain date only",
		"2026-12-01T00:00:00 old line",
		"2026-12-03T00:00:00 new line",
		"no timestamp at all",
	}
	got := filterSince(lines, "2026-12-02T00:00:00Z")
	want := []string{
		"2026-12-01 plain date only",
		"2026-12-03T00:00:00 new line",
		"no timestamp at all",
	}
	if len(got) != len(want) {
		t.Fatalf("filterSince kept %d lines, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("line %d = %q, want %q", i, got[i], want[i])
		}
	}
}
