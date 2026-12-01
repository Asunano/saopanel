package appinstall

// The files install shape: bytes land in the app tree and current/ points at
// them. Nothing is started, because the process that serves these files belongs
// to another app.

import (
	"context"
	"os"
	"path/filepath"

	"saopanel/internal/appstore/manifest"
)

// fetchAndUnpack puts the archive's bytes on disk: download, checksum, unpack,
// rename. It is the half both install shapes share.
func (i *Installer) fetchAndUnpack(ctx context.Context, app manifest.Manifest, dir string, p Progress) error {
	// The app directory has to exist before the download can land in it, and the
	// archive is cleaned up even when the checksum rejects it: a failed install
	// must leave the app directory exactly as it found it.
	if err := ensureAppTreeDir(filepath.Dir(dir)); err != nil {
		return coded(CodeDownload, "create app dir", err)
	}
	archive := dir + ".tar.gz"
	defer os.Remove(archive)
	progress(p, 15, "下载安装包")
	if err := i.fetch(ctx, app, archive); err != nil {
		return err
	}
	progress(p, 45, "解包")
	if err := i.unpack(archive, dir+".tmp"); err != nil {
		os.RemoveAll(dir + ".tmp")
		return err
	}
	if err := os.Rename(dir+".tmp", dir); err != nil {
		os.RemoveAll(dir + ".tmp")
		return coded(CodeUnpack, "move into place", err)
	}
	if err := ensureAppTreeDir(dir); err != nil {
		os.RemoveAll(dir)
		return coded(CodeUnpack, "ensure version dir", err)
	}
	// Templates are filled before anything points at the tree: a config with an
	// unfilled placeholder must not become the running version.
	if err := i.renderFiles(app, dir); err != nil {
		os.RemoveAll(dir)
		return err
	}
	return nil
}

// installFiles is the install shape without a service: phpMyAdmin's bytes land
// in the app tree and current/ points at them. There is no unit to write, no
// port to probe and no config test to run — the server that serves the files
// belongs to another app, and pretending otherwise here would start a second
// process nobody owns.
func (i *Installer) installFiles(ctx context.Context, app manifest.Manifest, p Progress) error {
	dir := i.VersionDir(app.ID, app.Dir())
	progress(p, 5, "检查架构")
	if err := app.Compatible(i.env.Arch()); err != nil {
		return coded(CodeIncompatible, err.Error(), nil)
	}
	if _, err := os.Stat(dir); err != nil {
		if err := i.fetchAndUnpack(ctx, app, dir, p); err != nil {
			return err
		}
	} else if err := ensureAppTreeDir(dir); err != nil {
		return coded(CodeUnpack, "ensure version dir", err)
	}
	previous, hadPrevious := i.currentTarget(app.ID)
	if err := i.rememberPrevious(app.ID, previous); err != nil {
		os.RemoveAll(dir)
		return err
	}
	if err := i.pointCurrent(app.ID, dir); err != nil {
		os.RemoveAll(dir)
		i.forgetPrevious(app.ID)
		return err
	}
	if hadPrevious {
		i.log.Info("files app switched", "app", app.ID, "from", previous, "to", dir)
	}
	i.forgetPrevious(app.ID)
	progress(p, 100, "文件已就位")
	return i.verifyCurrent(app)
}
