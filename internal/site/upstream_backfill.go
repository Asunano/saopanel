package site

// Upstream backfill: 0019 adds the column; a proxy site created before it has
// no value there even though its current configuration already names one. The
// backfill reads the current version's bytes and updates only the index row.
// It never renders a configuration and never creates a version.

import (
	"context"
	"errors"
	"regexp"
	"strings"
)

var proxyPassDirective = regexp.MustCompile(`\bproxy_pass\s+(\S+)\s*;`)

// BackfillSiteUpstream fills sp_sites.upstream for proxy rows that do not have
// one yet. It is idempotent: a row with a non-empty upstream is left alone.
func (s *Store) BackfillSiteUpstream(ctx context.Context) (int, error) {
	sites, err := s.List(ctx)
	if err != nil {
		return 0, err
	}
	updated := 0
	for _, site := range sites {
		if site.Runtime != RuntimeProxy || strings.TrimSpace(site.Upstream) != "" {
			continue
		}
		current, err := s.CurrentVersion(ctx, site.ID)
		if errors.Is(err, ErrNoCurrent) {
			continue
		}
		if err != nil {
			return updated, err
		}
		if current.Conf == "" {
			continue
		}
		upstream, ok := parseProxyPass(current.Conf)
		if !ok {
			continue
		}
		n, err := s.w.ExecResult(ctx,
			`UPDATE sp_sites SET upstream = ? WHERE id = ? AND upstream = ''`,
			upstream, site.ID)
		if err != nil {
			return updated, err
		}
		if n > 0 {
			updated++
		}
	}
	return updated, nil
}

// parseProxyPass extracts one unambiguous upstream from rendered nginx bytes.
// The two accepted shapes are the ones the proxy template writes:
//
//	proxy_pass http://host:port;
//	proxy_pass http://unix:/path:/;
//
// Multiple different values are ambiguous and are skipped rather than guessed.
func parseProxyPass(conf string) (string, bool) {
	values := map[string]bool{}
	for _, line := range strings.Split(conf, "\n") {
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		for _, match := range proxyPassDirective.FindAllStringSubmatch(line, -1) {
			raw, ok := proxyPassUpstream(match[1])
			if !ok {
				return "", false
			}
			normalized, err := NormalizeUpstream(raw)
			if err != nil {
				return "", false
			}
			values[normalized] = true
		}
	}
	if len(values) != 1 {
		return "", false
	}
	for value := range values {
		return value, true
	}
	return "", false
}

func proxyPassUpstream(target string) (string, bool) {
	if !strings.HasPrefix(target, "http://") {
		return "", false
	}
	raw := strings.TrimPrefix(target, "http://")
	if strings.HasPrefix(raw, "unix:") {
		if !strings.HasSuffix(raw, ":/") {
			return "", false
		}
		raw = strings.TrimSuffix(raw, ":/")
	}
	return raw, raw != ""
}
