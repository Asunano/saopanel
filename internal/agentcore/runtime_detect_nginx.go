package agentcore

// Whether a distro nginx is already tied to the panel, as the runtime list
// reports it. The answer is read from the takeover's pointer symlink; nginx
// is never executed for it.

import (
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/paths"
)

// nginxPointerPaths lists the fixed locations the takeover leaves its pointer
// symlink in: a Debian nginx reads conf.d/*.conf inside http{}, the Alpine
// package reads http.d/*.conf there. The body the link points at is always
// the panel's own <root>/etc/nginx/saopanel.conf.
func nginxPointerPaths() []string {
	confD := paths.NginxConfDir()
	return []string{
		filepath.Join(confD, "saopanel.conf"),
		filepath.Join(filepath.Dir(confD), "http.d", "saopanel.conf"),
	}
}

// hostNginxAdopted reports whether a distro nginx has been tied to the panel:
// one of the fixed pointer paths is a symlink to the panel's include file, and
// that file still carries the site-conf include. Anything else at the pointer
// path — a regular file, or a link somewhere else — is foreign and is not
// adoption. Nothing is executed; the answer is read from the filesystem.
//
// Boundary: only the pointer symlink and the include body are read; the host's
// nginx.conf is not parsed. If the host config was rolled back (the include
// directory no longer read inside http{}) while the symlink was left in place,
// the runtime list still reports managed. The plan is still the authority on
// what the host really reads.
func (d *runtimeDetector) hostNginxAdopted() bool {
	for _, pointer := range d.nginxPointers {
		if state, err := symlinkStatus(pointer, d.includePath); err != nil || state != "ok" {
			continue
		}
		if nginxIncludeHasSites(d.includePath, d.siteConfDir) {
			return true
		}
	}
	return false
}

// nginxIncludeHasSites reports whether the panel's include file still points
// at the site-conf directory. The adopt step writes exactly that line; a file
// at the right path with another body is not what the panel left behind.
func nginxIncludeHasSites(path, siteConfDir string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	want := "include " + strings.TrimSuffix(siteConfDir, "/") + "/*.conf"
	return strings.Contains(string(raw), want)
}
