package exec

// The site argument checks: what the agent would reject, and the id contract
// the agent enforces. The agent stays the authority; this is the cheap half,
// so a bad form never shows an approval card.

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// checkSiteShape rejects what the agent would reject, so a bad form never shows
// an approval card. The agent stays the authority; this is the cheap half.
func checkSiteShape(f siteFields) error {
	if len(f.Domains) == 0 {
		return fmt.Errorf("args_invalid: domains is required")
	}
	switch f.Runtime {
	case "", "static", "php", "proxy":
	default:
		return fmt.Errorf("args_invalid: runtime must be static, php or proxy")
	}
	if f.Runtime == "proxy" && strings.TrimSpace(f.Upstream) == "" {
		return fmt.Errorf("args_invalid: upstream is required for a proxy site")
	}
	if f.Runtime == "php" && strings.TrimSpace(f.PHPVersion) == "" {
		return fmt.Errorf("args_invalid: php_version is required for a php site")
	}
	if f.Listen != 0 && (f.Listen < 1 || f.Listen > 65535) {
		return fmt.Errorf("args_invalid: listen must be a TCP port")
	}
	return nil
}

// siteIDMaxLen is the agent's id ceiling (internal/site/model.go).
const siteIDMaxLen = 32

// siteIDPattern is the agent's id contract: a lowercase slug, never a domain.
// It is the same rule as internal/site/model.go (`^[a-z0-9][a-z0-9-]{0,31}$`):
// the first character must be a letter or a digit, so an id like "-shop" is
// refused here instead of burning a human approval on a call the agent would
// reject with id_invalid. The two sides must not drift apart again.
var siteIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// siteID validates one explicit site id argument. The agent lowercases before
// it validates, so doing the same here rejects only what the agent would reject.
func siteID(v string) (string, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" {
		return "", fmt.Errorf("args_invalid: id is required")
	}
	if !siteIDPattern.MatchString(v) {
		return "", fmt.Errorf("args_invalid: id must be 1-32 lowercase letters, digits or hyphens")
	}
	return v, nil
}

// siteIDArg resolves the id of a preview/create call. An explicit id is
// validated (and the refusal names the slug the domain would have produced); an
// omitted one is derived from the primary domain, so the schema's "omit it"
// promise is true instead of a guaranteed id_required from the agent.
func siteIDArg(explicit string, domains []string) (string, error) {
	if strings.TrimSpace(explicit) != "" {
		id, err := siteID(explicit)
		if err != nil && len(domains) > 0 {
			if derived := deriveSiteID(domains[0]); derived != "" {
				return "", fmt.Errorf("%w; omit it to derive %q from the domain", err, derived)
			}
		}
		return id, err
	}
	domain := ""
	if len(domains) > 0 {
		domain = domains[0]
	}
	id := deriveSiteID(domain)
	if id == "" {
		return "", fmt.Errorf("args_invalid: cannot derive a site id from domain %q; "+
			"pass id explicitly (1-32 lowercase letters, digits or hyphens)", domain)
	}
	return id, nil
}

// deriveSiteID turns a domain into the slug the agent accepts: lowercase, every
// rune outside [a-z0-9] becomes '-', runs collapse, the ends are trimmed and the
// result is cut to siteIDMaxLen. An empty answer means the domain cannot name a
// site and the caller must pass an id.
func deriveSiteID(domain string) string {
	var b strings.Builder
	b.Grow(len(domain))
	lastHyphen := false
	for _, r := range strings.ToLower(strings.TrimSpace(domain)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastHyphen = false
			continue
		}
		if !lastHyphen {
			b.WriteByte('-')
			lastHyphen = true
		}
	}
	id := strings.Trim(b.String(), "-")
	if len(id) > siteIDMaxLen {
		// Trimming again keeps the cut from leaving a trailing hyphen.
		id = strings.Trim(id[:siteIDMaxLen], "-")
	}
	return id
}

// siteVersion reads the site's current resource version, which the update route
// requires as its concurrency precondition.
func (r *Runner) siteVersion(ctx context.Context, id string) (int, error) {
	out, err := r.call(ctx, "GET", "/v1/sites/"+id, nil, nil, time.Minute)
	if err != nil {
		return 0, err
	}
	var site struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(out, &site); err != nil || site.Version == 0 {
		return 0, fmt.Errorf("agent_bad_response: 站点记录缺少 version")
	}
	return site.Version, nil
}

// argsErr turns a decode failure into the code the loop shows the model.
func argsErr(err error) error {
	return fmt.Errorf("args_invalid: %v", err)
}
