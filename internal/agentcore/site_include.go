package agentcore

// The single include pointer under /etc/nginx, when the serving nginx is a
// distro build rather than the store's own binary.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// ensureInclude writes the one include pointer, and refuses to replace a file
// that is not ours.
//
// It is only needed for a distro nginx reading /etc/nginx/nginx.conf. The panel's
// own nginx includes the site directory from the config it was built with, and on
// a machine that never had a distro nginx there is no /etc/nginx at all — trying
// to create it is what made every site apply fail on a clean Debian with
// "mkdir /etc/nginx: read-only file system" (the agent's unit grants
// /etc/nginx/conf.d, not its parent, and a path absent at unit start stays
// read-only).
func (m *SiteManager) ensureInclude(ctx context.Context) error {
	if t, err := m.nginx(); err == nil && t.owned {
		return nil
	}
	want := includeBody(m.opts.ConfDir)
	cur, err := os.ReadFile(m.opts.IncludePath)
	switch {
	case err == nil:
		if strings.TrimSpace(string(cur)) != strings.TrimSpace(want) {
			return &codedError{code: "include_conflict",
				msg: m.opts.IncludePath + " exists and was not written by saopanel; refusing to replace it"}
		}
		return nil
	case os.IsNotExist(err):
		if err := os.MkdirAll(filepath.Dir(m.opts.IncludePath), 0o755); err != nil {
			return err
		}
		return writeAtomic(m.opts.IncludePath, []byte(want), 0o644)
	default:
		return err
	}
}

func includeBody(confDir string) string {
	return "# Managed by saopanel; do not edit. Site files live in " + confDir + ".\n" +
		"include " + strings.TrimSuffix(confDir, "/") + "/*.conf;\n"
}
