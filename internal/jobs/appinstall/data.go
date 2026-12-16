package appinstall

// P9-2 M-5: the data directory's only two operations. The manifest cannot name
// this tree (it lives beside the apps root, outside a manifest's allowed
// removal scope), so an uninstall's delete-data choice is implemented here with
// its own guard instead of being inferred from Remove/Keep.

import (
	"os"
	"path/filepath"

	"saopanel/internal/appstore/manifest"
)

// appDataDir is the app's persistent data tree, the same path the installer
// creates for a runtime with data_dir and the docker spec binds {data} to.
func (i *Installer) appDataDir(id string) string {
	return filepath.Join(filepath.Dir(i.root), "data", id)
}

// removeDataTree deletes exactly <data>/<id>, the one persistent tree this
// installer creates for an app. It refuses a symlink and any path that is not
// strictly inside the data root, so a crafted id or a replaced directory cannot
// widen the delete. A missing tree is a success: the operator asked for absence.
func (i *Installer) removeDataTree(app manifest.Manifest) error {
	root := filepath.Clean(filepath.Join(filepath.Dir(i.root), "data"))
	data := filepath.Clean(i.appDataDir(app.ID))
	if data == root || !within(root, data) {
		return coded(CodeManifest, "the data directory leaves the data root", nil)
	}
	info, err := os.Lstat(data)
	if os.IsNotExist(err) {
		i.log.Info("uninstall.keep_data", "app", app.ID, "data", data, "kept", false)
		return nil
	}
	if err != nil {
		return coded("remove_failed", "inspect "+data, err)
	}
	if !info.IsDir() {
		return coded(CodeManifest, "the data path is not a directory", nil)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return coded(CodeManifest, "the data directory is a symlink", nil)
	}
	if err := os.RemoveAll(data); err != nil {
		i.log.Error("uninstall.remove_data", "app", app.ID, "path", data, "err", err)
		return coded("remove_failed", "remove "+data, err)
	}
	i.log.Info("uninstall.remove_data", "app", app.ID, "path", data)
	return nil
}
