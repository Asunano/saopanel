package appinstall

// Web App payloads: fetch, verify and unpack the bytes a PHP application
// serves. There is no unit to start and no runtime test to run, so this is the
// first half of Install with the service half deliberately absent.

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"saopanel/internal/appstore/manifest"
)

// PayloadDir is <apps>/<id>/<version>-<build>/payload.
func (i *Installer) PayloadDir(app manifest.Manifest) string {
	return filepath.Join(i.VersionDir(app.ID, app.Dir()), "payload")
}

// InstallPayload downloads and unpacks a webapp package into its version
// directory. It never writes a unit and never starts anything.
func (i *Installer) InstallPayload(ctx context.Context, app manifest.Manifest, p Progress) (string, error) {
	if !app.IsWebApp() {
		return "", coded(CodeManifest, "app is not a webapp", nil)
	}
	if _, err := i.uninstallPlan(app); err != nil {
		return "", err
	}
	if err := app.Compatible(i.env.Arch()); err != nil {
		return "", coded(CodeIncompatible, err.Error(), nil)
	}
	unlock, err := i.lock(app.ID)
	if err != nil {
		return "", err
	}
	defer unlock()
	if err := i.ensureAppsRoot(); err != nil {
		return "", coded(CodeDownload, "create app root", err)
	}

	dir := i.VersionDir(app.ID, app.Dir())
	payload := filepath.Join(dir, "payload")
	if info, err := os.Stat(payload); err == nil && info.IsDir() {
		progress(p, 100, "已解包")
		return payload, nil
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return "", coded(CodeDownload, "create app dir", err)
	}
	archive := dir + ".tar.gz"
	defer os.Remove(archive)
	progress(p, 15, "下载安装包")
	if err := i.fetch(ctx, app, archive); err != nil {
		return "", err
	}
	progress(p, 55, "解包")
	tmp := dir + ".tmp"
	_ = os.RemoveAll(tmp)
	if err := i.unpack(archive, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return "", err
	}
	if _, err := os.Stat(filepath.Join(tmp, "payload")); err != nil {
		_ = os.RemoveAll(tmp)
		return "", coded(CodeUnpack, "the archive has no payload/ directory", err)
	}
	// A crashed earlier attempt can leave the version directory without a
	// payload. It is not a working install, so replace it.
	_ = os.RemoveAll(dir)
	if err := os.Rename(tmp, dir); err != nil {
		_ = os.RemoveAll(tmp)
		return "", coded(CodeUnpack, "move into place", err)
	}
	progress(p, 100, "已解包")
	return filepath.Join(dir, "payload"), nil
}

// RemovePayload deletes the versioned payload tree. The site root is not part
// of this: a Web App uninstall keeps /www for the operator.
func (i *Installer) RemovePayload(_ context.Context, app manifest.Manifest) error {
	if !app.IsWebApp() {
		return coded(CodeManifest, "app is not a webapp", nil)
	}
	dir := i.VersionDir(app.ID, app.Dir())
	if err := os.RemoveAll(dir); err != nil {
		return coded(CodeUninstallIncomplete, "remove payload", err)
	}
	if err := os.Remove(filepath.Join(i.root, app.ID, "current")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return coded(CodeUninstallIncomplete, "remove current link", err)
	}
	return nil
}
