package site

// Local startup backfill. It runs after migrations and before the reconciler:
// versions first (the upstream parser reads them), then upstreams. A panel that
// has no local site-conf directory is a remote/agent-backed deployment; it
// skips the file-reading half explicitly instead of marking every site missing.

import (
	"context"
	"os"
	"path/filepath"
)

// BackfillReport is what the startup call logs.
type BackfillReport struct {
	LocalFiles bool
	Versions   int
	Upstreams  int
}

// BackfillLocal runs the two startup backfills in order.
func (s *Store) BackfillLocal(ctx context.Context, confDir string) (BackfillReport, error) {
	report := BackfillReport{}
	if confDir != "" {
		if info, err := os.Stat(confDir); err == nil && info.IsDir() {
			report.LocalFiles = true
			count, err := s.BackfillSiteVersions(ctx, confDirReader(confDir))
			if err != nil {
				return report, err
			}
			report.Versions = count
		}
	}
	count, err := s.BackfillSiteUpstream(ctx)
	if err != nil {
		return report, err
	}
	report.Upstreams = count
	return report, nil
}

func confDirReader(dir string) ConfReader {
	return func(siteID string) (string, bool) {
		raw, err := os.ReadFile(filepath.Join(dir, ConfigFileName(siteID)))
		if err != nil {
			return "", false
		}
		return string(raw), true
	}
}
