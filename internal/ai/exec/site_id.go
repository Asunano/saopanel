package exec

// The site argument checks: what the agent would reject, and the id contract
// the agent enforces. The agent stays the authority; this is the cheap half,
// so a bad form never shows an approval card.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	sitemodel "saopanel/internal/site"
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

// siteIDMaxLen is the agent's id ceiling (internal/site.MaxSiteIDLen).
const siteIDMaxLen = sitemodel.MaxSiteIDLen

// siteID validates one explicit site id argument. The agent lowercases before
// it validates, so doing the same here rejects only what the agent would
// reject. The rule is the agent's own ValidSiteID: a domain/IP or single label,
// dots preserved (106.52.84.51, www.baidu.com), never a hyphenated slug.
func siteID(v string) (string, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" {
		return "", fmt.Errorf("args_invalid: id is required")
	}
	if !sitemodel.ValidSiteID(v) {
		return "", fmt.Errorf("args_invalid: id must be a lowercase domain or name (letters, digits, dots or hyphens, max %d)", siteIDMaxLen)
	}
	return v, nil
}

// siteIDArg resolves the id of a preview/create call. An explicit id is
// validated; an omitted one is derived from the primary domain, so the schema's
// "omit it" promise is true instead of a guaranteed id_required from the agent.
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
			"pass id explicitly (a lowercase domain or name, max %d)", domain, siteIDMaxLen)
	}
	return id, nil
}

// deriveSiteID turns a domain into the site id the agent accepts: the domain
// itself, lowercase, with a trailing dot removed. Dots stay in place so
// www.baidu.com becomes www.baidu.com and 106.52.84.51 stays 106.52.84.51.
// An empty answer means the domain cannot name a site and the caller must pass
// an id.
func deriveSiteID(domain string) string {
	id := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	if !sitemodel.ValidSiteID(id) {
		return ""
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
