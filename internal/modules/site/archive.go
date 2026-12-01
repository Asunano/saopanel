package site

// Deleting a site, and putting it back.
//
// The order of operations is the whole of this file:
//
//	1 the trash entry is written
//	2 the configuration is archived on the node
//	3 the row is removed and the version is marked trashed
//
// Step 3 can fail after step 2 succeeded, and that is the interesting case:
// the configuration is in the trash and the row is still there, so the site
// is a row with no configuration. It has to be put back - the file moved out
// of the trash and the trash entry removed - because a site that cannot serve
// is worse than a delete that was refused.
//
// The web root is not part of any of this. It is the operator's data, it was
// never the panel's to delete, and a site that comes back from the trash
// comes back with its content.

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	sitemodel "saopanel/internal/site"
)

// archiveOutcome is what the archive did.
type archiveOutcome struct {
	// TrashPath is where the configuration went on the node.
	TrashPath string
}

// Archive deletes a site, keeping it recoverable for thirty days.
//
// The web root stays. It always has.
func (m *Module) Archive(ctx context.Context, id string) error {
	st, err := m.store()
	if err != nil {
		return err
	}
	archiver, err := m.archiver()
	if err != nil {
		return err
	}
	trash, err := m.trashStore()
	if err != nil {
		return err
	}

	lock := m.lockFor(id)
	if !lock.tryLock() {
		return &sitemodel.Error{
			CodeName: CodeSiteBusy,
			Msg:      fmt.Sprintf("another change to site %s is in progress", id)}
	}
	defer lock.unlock()

	v, err := st.Get(ctx, id)
	if err != nil {
		return err
	}
	return m.archiveSite(ctx, st, archiver, trash, v)
}

// archiveSite retires one site, once the lock is held.
//
// The order is the whole of it:
//
//	1 the trash entry is written
//	2 the configuration is archived on the node
//	3 the row is removed and the version is marked trashed
//
// Step 3 can fail after step 2 succeeded, and that is the interesting case:
// the configuration is in the trash and the row is still there, so the site
// is a row with no configuration. It has to be put back.
func (m *Module) archiveSite(ctx context.Context, st Store, archiver Archiver, trash TrashStore, v sitemodel.Site) error {
	bindingsJSON, err := m.snapshotSiteDatabases(ctx, v.ID)
	if err != nil {
		return fmt.Errorf("the site database bindings could not be snapshotted: %w", err)
	}
	// The trash entry is written first. If the archive on the node fails,
	// nothing has moved yet and the entry can simply be removed.
	entry := sitemodel.Trash{
		ID:           m.trashID(v.ID),
		SiteID:       v.ID,
		SiteJSON:     siteJSON(v),
		BindingsJSON: bindingsJSON,
		Conf:         m.currentConf(ctx, v),
		Version:      v.Version,
		DeletedAt:    time.Now().UTC(),
		Actor:        "panel",
		Tool:         "site.delete",
	}
	if err := trash.InsertTrash(ctx, entry); err != nil {
		return fmt.Errorf("the site could not be put in the trash: %w", err)
	}

	// The configuration moves to the trash on the node. If this fails, the
	// trash entry goes away again and the site is untouched.
	arc, err := m.archiveOnNode(ctx, v.ID)
	if err != nil {
		if delErr := trash.DeleteTrash(ctx, entry.ID); delErr != nil {
			m.log().Error("site.archive.trash_cleanup", "id", v.ID, "err", delErr)
		}
		return err
	}

	// The row goes and the version is marked trashed, in one transaction.
	if err := archiver.ArchiveSite(ctx, v.ID, entry.ID); err != nil {
		// The configuration is in the trash and the row is still there. Put
		// the configuration back, so the site is whole again, and remove the
		// trash entry that described a deletion that did not happen.
		m.restoreAfterFailedArchive(ctx, v, arc, entry)
		return fmt.Errorf("the configuration was archived but the row was not removed: %w", err)
	}

	m.log().Info("site.archive", "id", v.ID, "root_kept", v.Root, "trash", entry.ID)
	return nil
}

// trashID is the id of a trash entry.
//
// It carries the site id and the moment of the deletion, and both are
// needed: the site id says whose it is, and the timestamp says which
// deletion it is. A site that is deleted, restored and deleted again leaves
// two entries, and the second one must not collide with the first - the
// primary key would refuse it, and the delete would fail for a reason that
// has nothing to do with the operator's click.
//
// The timestamp is not the only thing that makes it unique: two deletions in
// the same nanosecond would still collide, so a counter that never repeats
// within a process is part of it too.
func (m *Module) trashID(siteID string) string {
	return fmt.Sprintf("trash-%s-%d-%d", siteID, time.Now().UnixNano(), m.trashSeq.Add(1))
}

// restoreAfterFailedArchive undoes a half-finished delete.
//
// The configuration goes back where it was and the trash entry goes away. The
// site is then exactly what it was before the delete was asked for.
func (m *Module) restoreAfterFailedArchive(ctx context.Context, v sitemodel.Site, arc archiveOutcome, entry sitemodel.Trash) {
	trash, err := m.trashStore()
	if err == nil {
		if err := trash.DeleteTrash(ctx, entry.ID); err != nil {
			m.log().Error("site.archive.trash_delete", "id", v.ID, "err", err)
		}
	}
	if _, err := m.unarchiveOnNode(ctx, v.ID); err != nil {
		// This is the bad case: the row is there, the trash entry is gone,
		// and the configuration is in the trash. Say so loudly.
		m.log().Error("site.archive.restore_failed", "id", v.ID, "err", err,
			"trash_path", arc.TrashPath)
		return
	}
	m.log().Warn("site.archive.rolled_back", "id", v.ID)
}

// archiveOnNode tells the node to move the configuration aside.
func (m *Module) archiveOnNode(ctx context.Context, id string) (archiveOutcome, error) {
	c, err := m.caller()
	if err != nil {
		return archiveOutcome{}, err
	}
	raw, err := json.Marshal(map[string]string{"id": id})
	if err != nil {
		return archiveOutcome{}, err
	}
	_, data, err := c.Call(ctx, "site.archive", raw)
	if err != nil {
		return archiveOutcome{}, linkError("site.archive", err)
	}
	var res struct {
		OK        bool   `json:"ok"`
		Code      string `json:"code"`
		Msg       string `json:"msg"`
		TrashPath string `json:"trash_path"`
	}
	if len(data) > 0 && json.Unmarshal(data, &res) == nil && !res.OK && res.Code != "" {
		return archiveOutcome{}, &sitemodel.Error{CodeName: res.Code, Msg: res.Msg}
	}
	return archiveOutcome{TrashPath: res.TrashPath}, nil
}

// unarchiveOnNode tells the node to put the configuration back.
func (m *Module) unarchiveOnNode(ctx context.Context, id string) (archiveOutcome, error) {
	c, err := m.caller()
	if err != nil {
		return archiveOutcome{}, err
	}
	raw, err := json.Marshal(map[string]string{"id": id})
	if err != nil {
		return archiveOutcome{}, err
	}
	_, data, err := c.Call(ctx, "site.unarchive", raw)
	if err != nil {
		return archiveOutcome{}, linkError("site.unarchive", err)
	}
	var res struct {
		OK        bool   `json:"ok"`
		Code      string `json:"code"`
		Msg       string `json:"msg"`
		TrashPath string `json:"trash_path"`
	}
	if len(data) > 0 && json.Unmarshal(data, &res) == nil && !res.OK && res.Code != "" {
		return archiveOutcome{}, &sitemodel.Error{CodeName: res.Code, Msg: res.Msg}
	}
	return archiveOutcome{TrashPath: res.TrashPath}, nil
}

// siteJSON is the row as the trash keeps it.
//
// The trash is what a restore reads back, so it holds the whole row and not
// only the fields the site list shows.
func siteJSON(v sitemodel.Site) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(raw)
}

// currentConf reads the configuration the site is serving.
//
// It comes from the version history, because that is where the bytes are: the
// panel does not own the file, and the file may live on another machine. A
// site with no version yet has no configuration to keep, which is not an
// error - there is nothing to restore.
func (m *Module) currentConf(ctx context.Context, v sitemodel.Site) string {
	versions, err := m.versionStore()
	if err != nil {
		return ""
	}
	if v.Version <= 0 {
		return ""
	}
	ver, err := versions.GetVersion(ctx, v.ID, v.Version)
	if err != nil {
		m.log().Error("site.archive.read_conf", "id", v.ID, "version", v.Version, "err", err)
		return ""
	}
	return ver.Conf
}

// archiver returns the retire operation, or a coded error when there is
// none.
func (m *Module) archiver() (Archiver, error) {
	if m.deps.Archiver == nil {
		return nil, &sitemodel.Error{CodeName: CodeNoStore,
			Msg: "this panel cannot retire sites"}
	}
	return m.deps.Archiver, nil
}

// trashStore returns the recycle bin, or a coded error when there is none.
func (m *Module) trashStore() (TrashStore, error) {
	if m.deps.Trash == nil {
		return nil, &sitemodel.Error{CodeName: CodeNoStore,
			Msg: "this panel has no recycle bin"}
	}
	return m.deps.Trash, nil
}
