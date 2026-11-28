// Package providerpolicy holds the rules for an existing provider row.
//
// It is pure: no database, no syscalls, no HTTP. provider.Service uses it for
// every write, and the Windows test suite can exercise the legacy-row rules
// even though the provider package itself needs Unix file flags to build.
package providerpolicy

import (
	"fmt"
	"strings"

	"saopanel/internal/ai/endpoint"
)

// Row is the part of ai_providers the policy needs. A bad URL is computed from
// the stored base_url every time; it is not a column that can go stale.
type Row struct {
	ID      string
	Kind    string
	BaseURL string
	Model   string
	Enabled bool
}

// ErrUnusable is endpoint.ErrInvalid with the operator's only repair spelled
// out. errors.Is(err, endpoint.ErrInvalid) stays true, so the HTTP layer maps
// it to provider_base_url_invalid without a second rule.
var ErrUnusable = fmt.Errorf(
	"%w: 该行地址不合规，只能停用或删除后重新添加", endpoint.ErrInvalid)

// Valid reports whether a stored or submitted URL still follows the one rule.
func Valid(raw string) bool {
	_, err := endpoint.NormalizeBaseURL(raw)
	return err == nil
}

// Match returns the row a save request names. Exact matching first keeps a
// legacy row addressable (its only permitted write is enabled=false); canonical
// matching second keeps a legal ".../v1/" row from becoming a duplicate.
func Match(rows []Row, kind, rawURL, model string) (int, bool) {
	kind = strings.ToLower(strings.TrimSpace(kind))
	model = strings.TrimSpace(model)
	raw := strings.TrimSpace(rawURL)
	trimmed := strings.TrimRight(raw, "/")
	for i, row := range rows {
		if row.Kind == kind && row.Model == model &&
			strings.TrimRight(strings.TrimSpace(row.BaseURL), "/") == trimmed {
			return i, true
		}
	}
	normalized, err := endpoint.NormalizeBaseURL(raw)
	if err != nil {
		return -1, false
	}
	for i, row := range rows {
		if row.Kind != kind || row.Model != model {
			continue
		}
		rowURL, err := endpoint.NormalizeBaseURL(row.BaseURL)
		if err == nil && rowURL == normalized {
			return i, true
		}
	}
	return -1, false
}

// CheckExisting enforces the legacy-row contract:
//   - enabled=true is always refused, including a no-op save of an old enabled row;
//   - a new key is refused, because rekeying is another way to keep it running;
//   - enabled=false with no key is the one allowed repair, and delete is the other.
func CheckExisting(row Row, enabled, hasKey bool) error {
	if Valid(row.BaseURL) {
		return nil
	}
	if enabled || hasKey {
		return ErrUnusable
	}
	return nil
}
