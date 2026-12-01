package main

import (
	"path/filepath"

	backuppkg "saopanel/internal/backup"
	"saopanel/internal/paths"
)

// remoteBackupFor converts the panel.yaml block into the one provider the
// backup services use. A disabled block is (nil, nil), which keeps every local
// backup path unchanged.
func remoteBackupFor(b *boot) (*backuppkg.Remote, error) {
	root := b.dataDir
	if root == "" {
		root = paths.Root()
	}
	local := filepath.Join(paths.Under(root).State(), "backups", "remote")
	return backuppkg.NewRemote(b.cfg.Backup.Remote.StorageConfig(local))
}
