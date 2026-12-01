package logs

import "testing"

func TestDefaultSourcesRespectJournalAvailability(t *testing.T) {
	for _, src := range defaultSources("", "", false) {
		if src.Kind == KindJournal {
			t.Fatalf("journal source %q registered without a usable journal", src.ID)
		}
	}
	journals := 0
	for _, src := range defaultSources("", "", true) {
		if src.Kind == KindJournal {
			journals++
		}
	}
	if journals != 2 {
		t.Fatalf("journal sources = %d, want 2", journals)
	}
}
