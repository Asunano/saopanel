package appstore

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/appstore/state"
)

var (
	installedVersionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+(\.[0-9]+)?$`)
	installedBuildPattern   = regexp.MustCompile(`^sao-r[0-9]+$`)
)

// restoreDiskVersion repairs the version identity after a failed install or
// upgrade. Installer rollback leaves current/ on the version that is actually
// serving; the child row may already name the failed new version.
func (m *Module) restoreDiskVersion(ctx context.Context, mf manifest.Manifest, msg string) {
	version, build, ok := m.currentVersion(mf)
	if !ok {
		return
	}
	rec, found, err := m.deps.State.Get(ctx, mf.ID)
	if err != nil || !found {
		return
	}
	rec.Version, rec.Build = version, build
	rec.VersionDir = version + "-" + build
	rec.State, rec.Message = state.Running, msg
	if rec.Unit == "" {
		rec.Unit = unitOf(mf)
	}
	_ = m.deps.State.Put(ctx, rec)
}

func (m *Module) currentVersion(mf manifest.Manifest) (string, string, bool) {
	target, err := os.Readlink(filepath.Join(m.deps.AppsRoot, mf.ID, "current"))
	if err != nil {
		return "", "", false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(m.deps.AppsRoot, mf.ID, target)
	}
	base := filepath.Base(filepath.Clean(target))
	i := strings.LastIndex(base, "-sao-r")
	if i <= 0 {
		return "", "", false
	}
	version, build := base[:i], base[i+1:]
	if !installedVersionPattern.MatchString(version) || !installedBuildPattern.MatchString(build) {
		return "", "", false
	}
	if !m.payloadPresent(mf, target) {
		return "", "", false
	}
	return version, build, true
}
