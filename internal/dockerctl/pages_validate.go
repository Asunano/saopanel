package dockerctl

// Pagination/state validation shared by every list action. It lives beside the
// paging helpers rather than in normalize.go, which is at the file budget.

import "strings"

// NormalizeListState maps the card's coarse filter onto Docker states. Empty and
// "all" mean no filter.
func NormalizeListState(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "all":
		return "", nil
	case "running":
		return "running", nil
	case "stopped":
		return "stopped", nil
	default:
		return "", requestInvalid("state 必须是 all、running 或 stopped")
	}
}

// NormalizeListQuery validates the shared list page/search fields. limit=0
// keeps the historical unpaginated behaviour; a positive limit is capped so a
// client cannot ask one request to render an unbounded daemon.
func NormalizeListQuery(q string, limit, offset int) (string, int, int, error) {
	q = strings.TrimSpace(q)
	if len(q) > maxQuery || strings.ContainsAny(q, "\x00\r\n") {
		return "", 0, 0, requestInvalid("搜索词过长或含控制字符")
	}
	if limit < 0 || limit > maxListLimit {
		return "", 0, 0, requestInvalid("limit 必须在 0-500 之间")
	}
	if offset < 0 || offset > maxListOffset {
		return "", 0, 0, requestInvalid("offset 必须在 0-1000000 之间")
	}
	return q, limit, offset, nil
}
