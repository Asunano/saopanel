package approvalargs

import (
	"strings"
	"testing"
)

func TestTextAndLimit(t *testing.T) {
	if got := Text(nil); got != "{}" {
		t.Fatalf("empty = %q", got)
	}
	if got := Text([]byte(" { \"path\": \"x\" } ")); got != `{ "path": "x" }` {
		t.Fatalf("text = %q", got)
	}
	if TooLarge(strings.Repeat("a", Limit)) {
		t.Fatal("limit itself must be allowed")
	}
	if !TooLarge(strings.Repeat("a", Limit+1)) {
		t.Fatal("one byte over the limit must be refused")
	}
}
