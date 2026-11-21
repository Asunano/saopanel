package agentcore

// The trash: where a deleted site's configuration waits.
//
// The web root is not part of this. It is the operator's data, the panel has
// no business deleting it, and a site that comes back from the trash comes
// back with its content.
//
// The order of operations in Archive is the whole point. The file moves to
// the trash first, and only then is nginx told. If the move fails, nothing
// was touched and the site keeps serving. If the reload fails, the file goes
// back where it came from and nginx is told again, because a site whose file
// is gone but whose row is still in the panel is a broken site, and a broken
// site is worse than a refused deletion.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"saopanel/internal/site"
)

// Archive moves a site's configuration into the trash and reloads nginx.
//
// The file is moved, not copied: leaving it in place would mean nginx still
// serves a site the panel has deleted.
func (m *SiteManager) Archive(ctx context.Context, id string) SiteArchiveResult {
	if !validSiteID(id) {
		return SiteArchiveResult{Code: "args_invalid", Msg: "bad site id"}
	}
	m.fileMu.Lock()
	defer m.fileMu.Unlock()
	path := filepath.Join(m.opts.ConfDir, site.ConfigFileName(id))
	old, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// Nothing to archive. The site is already gone from nginx's
			// point of view, which is what the caller wanted.
			if err := m.syncProxyCommon(); err != nil {
				return SiteArchiveResult{Code: "write_failed", Msg: "sync " + proxyCommonFile + ": " + err.Error()}
			}
			return SiteArchiveResult{OK: true, ConfigPath: path}
		}
		return SiteArchiveResult{Code: "read_failed", Msg: err.Error(), ConfigPath: path}
	}
	if err := ensureTrashDir(m.opts.TrashDir); err != nil {
		return SiteArchiveResult{Code: "trash_failed", Msg: err.Error(), ConfigPath: path}
	}
	trash := trashPath(m.opts.TrashDir, id, time.Now())
	if err := moveFile(path, trash); err != nil {
		return SiteArchiveResult{Code: "archive_failed", Msg: err.Error(), ConfigPath: path}
	}
	if err := m.syncProxyCommon(); err != nil {
		res := SiteArchiveResult{
			Code:       "write_failed",
			Msg:        "sync " + proxyCommonFile + ": " + err.Error(),
			ConfigPath: path,
			TrashPath:  trash,
		}
		if m.restore(path, old, true) {
			res.Restored = true
			m.syncProxyCommonAfterRollback()
		}
		return res
	}
	// From here on the file is in the trash and nginx still serves it. Every
	// failure has to put it back.
	out := m.verifyOutcome(ctx, path, old, true)
	res := SiteArchiveResult{OK: out.OK, Code: out.Code, Msg: out.Msg, Output: out.Output}
	res.ConfigPath = path
	res.TrashPath = trash
	if !res.OK {
		// nginx refused the configuration without the site. Put the file
		// back and reload again, so the site that was serving keeps serving.
		if restored := m.restore(path, old, true); restored {
			res.Restored = true
			if t, err := m.nginx(); err == nil {
				_, _ = m.runCapped(ctx, t, "-s", "reload")
			}
		}
		return res
	}
	return res
}

// Unarchive puts a trashed configuration back where it came from.
//
// It is what the panel calls when the row deletion failed after the archive
// succeeded: the file has to go back, or the site is a row with no
// configuration and nginx serving nothing for it.
//
// The trash file is named with a timestamp, so the newest one for the site is
// the one that was archived last. That is the one to restore.
func (m *SiteManager) Unarchive(ctx context.Context, id string) SiteArchiveResult {
	if !validSiteID(id) {
		return SiteArchiveResult{Code: "args_invalid", Msg: "bad site id"}
	}
	m.fileMu.Lock()
	defer m.fileMu.Unlock()
	trash, err := m.latestTrashFile(id)
	if err != nil {
		return SiteArchiveResult{Code: "trash_not_found", Msg: err.Error()}
	}
	data, err := os.ReadFile(trash)
	if err != nil {
		return SiteArchiveResult{Code: "read_failed", Msg: err.Error(), TrashPath: trash}
	}
	path := filepath.Join(m.opts.ConfDir, site.ConfigFileName(id))
	if err := writeAtomic(path, data, 0o644); err != nil {
		return SiteArchiveResult{Code: "write_failed", Msg: err.Error(), ConfigPath: path, TrashPath: trash}
	}
	if err := m.syncProxyCommon(); err != nil {
		if removeErr := os.Remove(path); removeErr != nil && !os.IsNotExist(removeErr) {
			m.log.Error("site.unarchive.rollback", "path", path, "err", removeErr)
		}
		m.syncProxyCommonAfterRollback()
		return SiteArchiveResult{
			Code:       "write_failed",
			Msg:        "sync " + proxyCommonFile + ": " + err.Error(),
			ConfigPath: path,
			TrashPath:  trash,
		}
	}
	// The trash copy stays: the panel's row deletion is what decides whether
	// the archive happened. Removing the file here would make a failed
	// deletion unrecoverable.
	out := m.verifyOutcome(ctx, path, data, true)
	res := SiteArchiveResult{OK: out.OK, Code: out.Code, Msg: out.Msg, Output: out.Output}
	res.ConfigPath = path
	res.TrashPath = trash
	res.Restored = true
	return res
}

// PurgeTrash removes a trashed configuration for good.
//
// It removes the file and nothing else. The web root is not touched, ever:
// that directory belongs to the operator, and the panel deleting it because a
// site was deleted is exactly the mistake the trash exists to prevent.
func (m *SiteManager) PurgeTrash(ctx context.Context, id string) SitePurgeTrashResult {
	if !validSiteID(id) {
		return SitePurgeTrashResult{Code: "args_invalid", Msg: "bad site id"}
	}
	trash, err := m.latestTrashFile(id)
	if err != nil {
		// Nothing in the trash for this site. The desired state is already
		// reached.
		return SitePurgeTrashResult{OK: true}
	}
	if err := os.Remove(trash); err != nil && !os.IsNotExist(err) {
		return SitePurgeTrashResult{Code: "purge_failed", Msg: err.Error()}
	}
	return SitePurgeTrashResult{OK: true, Purged: true}
}

// latestTrashFile finds the most recent trashed file for a site.
//
// The trash file names carry a timestamp, so the newest one is the last
// archive. If there are none, the answer is an error rather than an empty
// path: an empty path would be a path relative to the working directory.
func (m *SiteManager) latestTrashFile(id string) (string, error) {
	matches, err := filepath.Glob(filepath.Join(m.opts.TrashDir, id+".*.conf"))
	if err != nil {
		return "", err
	}
	if len(matches) == 0 {
		return "", os.ErrNotExist
	}
	// The names sort by time because the timestamp is fixed width and zero
	// padded by the epoch format, so the last one is the newest.
	newest := matches[0]
	for _, p := range matches[1:] {
		if strings.Compare(p, newest) > 0 {
			newest = p
		}
	}
	return newest, nil
}
