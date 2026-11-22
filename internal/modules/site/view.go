package site

// Small shared pieces: how a row is annotated from the dump, and how this
// package turns an agent's failure into its own.

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	sitemodel "saopanel/internal/site"
)

// annotate marks each row against what nginx actually loaded.
//
// Three states, and the middle one is the one that matters:
//
//	managed    - nginx loaded our file for this site
//	unmanaged  - someone else's file serves this domain; ours never loaded
//	missing    - no block claims the domain at all
//
// A panel that only said "saved" would leave the operator staring at a 404 with
// no way to tell which of the three it is.
func annotate(rows []sitemodel.Site, blocks []sitemodel.ServerBlock, confDir string, httpPort, tlsPort int) {
	if tlsPort == 0 {
		tlsPort = 443
	}
	for i := range rows {
		v := &rows[i]
		siteHTTP := httpPort
		if siteHTTP == 0 {
			siteHTTP = v.Listen
		}
		v.ConfigPath = strings.TrimSuffix(confDir, "/") + "/" + sitemodel.ConfigFileName(v.ID)
		v.InNginx, v.NginxFile, v.NginxState, v.Conflict = false, "", "", ""
		if len(blocks) == 0 {
			continue
		}
		var foreign *sitemodel.ServerBlock
		for j := range blocks {
			b := &blocks[j]
			if b.File == v.ConfigPath {
				v.InNginx, v.NginxFile, v.NginxState = true, b.File, "managed"
				break
			}
			if foreign == nil {
				// Same domain on a different port is a different site. Only a
				// block that listens where this site is published can take its
				// traffic away.
				if !b.ListensOn(siteHTTP) && !(v.TLS && b.ListensOn(tlsPort)) {
					continue
				}
				if d := firstShared(*b, v.Domains); d != "" {
					foreign = b
					v.Conflict = d
				}
			}
		}
		if v.InNginx {
			v.Conflict = ""
			continue
		}
		if foreign != nil {
			v.NginxState, v.NginxFile = "unmanaged", foreign.File
			v.Conflict = fmt.Sprintf("%s is served by %s, not by saopanel", v.Conflict, foreign.File)
			continue
		}
		v.NginxState = "missing"
	}
}

// firstShared returns the first domain both the block and the site declare.
func firstShared(b sitemodel.ServerBlock, domains []string) string {
	for _, d := range domains {
		if contains(b.ServerNames, d) {
			return d
		}
	}
	return ""
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func isNotFound(err error) bool { return errors.Is(err, sitemodel.ErrNotFound) }

// asCoded pulls a stable code out of an error chain. The check is structural so
// this package does not grow a case per future error type.
func asCoded(err error, dst *interface{ Code() string }) bool {
	var c interface{ Code() string }
	if errors.As(err, &c) {
		*dst = c
		return true
	}
	return false
}

// linkError keeps the agent's code across the wire: the hub returns a
// LinkError whose CodeName is the agent's own (nginx_missing,
// nginx_test_failed, ...), and the page needs that code to explain itself.
func linkError(tool string, err error) error {
	var c interface{ Code() string }
	if asCoded(err, &c) {
		return &sitemodel.Error{CodeName: c.Code(), Msg: err.Error()}
	}
	return fmt.Errorf("%s: %w", tool, err)
}

// probeClient is loopback-only in spirit: no proxy (HTTP_PROXY would send the
// probe through an egress proxy and answer 403), no keep-alives (a probe is one
// request), no redirects (a 301 is an answer, not a detour).
func probeClient() *http.Client {
	return &http.Client{
		Timeout: 3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
	}
}
