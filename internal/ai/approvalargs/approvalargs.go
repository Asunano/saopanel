// Package approvalargs keeps the approval payload policy in one pure place.
//
// The modal may only approve arguments it can display in full. A call over the
// limit is refused before an approval row is created; truncating the modal and
// letting a human approve the invisible tail is the failure this prevents.
package approvalargs

import "strings"

// Limit is the largest argument blob a human may be asked to approve. A
// static page written by files.write needs more than 16 KiB, and the modal
// scrolls, so 64 KiB stays fully displayable while still bounded.
const Limit = 64 << 10

// Text returns the exact bytes the model sent, or "{}" for an empty blob.
func Text(raw []byte) string {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return "{}"
	}
	return s
}

// TooLarge reports whether the full text is beyond the approval budget.
func TooLarge(text string) bool { return len(text) > Limit }
