package site

// Reading the recycle bin and bringing a site back out of it. This is a
// separate file because the trash is a separate resource: a restore from the
// trash rebuilds a row, while a version restore keeps the row that exists.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	sitemodel "saopanel/internal/site"
)

// TrashList is the recycle-bin response.
type TrashList struct {
	Trash []sitemodel.TrashMeta `json:"trash"`
}

// TrashRestoreResult is what taking a site back out of the trash returns.
type TrashRestoreResult struct {
	Site             sitemodel.Site      `json:"site"`
	Trash            sitemodel.TrashMeta `json:"trash"`
	BindingsRestored int                 `json:"bindings_restored"`
	BindingWarnings  []string            `json:"binding_warnings,omitempty"`
}

// Trash lists the recycle bin.
func (m *Module) Trash(ctx context.Context) (TrashList, error) {
	trash, err := m.trashStore()
	if err != nil {
		return TrashList{}, err
	}
	list, err := trash.ListTrash(ctx)
	if err != nil {
		return TrashList{}, trashError(err)
	}
	return TrashList{Trash: list}, nil
}

// RestoreTrash brings a deleted site back through the six steps, using the
// configuration stored with the trash entry rather than a fresh rendering.
func (m *Module) RestoreTrash(ctx context.Context, trashID, actor, tool string) (TrashRestoreResult, error) {
	trash, err := m.trashStore()
	if err != nil {
		return TrashRestoreResult{}, err
	}
	entry, err := trash.GetTrash(ctx, trashID)
	if err != nil {
		return TrashRestoreResult{}, trashError(err)
	}
	if entry.Restored() {
		return TrashRestoreResult{}, coded(CodeTrashNotFound, "the trash entry was already restored")
	}
	snap, err := sitemodel.ParseSiteSnapshot(entry.SiteJSON)
	if err != nil {
		return TrashRestoreResult{}, fmt.Errorf("restore trash %s: %w", trashID, err)
	}

	lock := m.lockFor(snap.ID)
	if !lock.tryLock() {
		return TrashRestoreResult{}, coded(CodeSiteBusy, fmt.Sprintf("another change to site %s is in progress", snap.ID))
	}
	defer lock.unlock()

	st, err := m.store()
	if err != nil {
		return TrashRestoreResult{}, err
	}
	versions, err := m.versionStore()
	if err != nil {
		return TrashRestoreResult{}, err
	}
	plan, err := m.trashRestorePlan(ctx, st, versions, entry, snap, actor, tool)
	if err != nil {
		return TrashRestoreResult{}, err
	}
	result, err := m.finishRestore(ctx, st, versions, plan)
	if err != nil {
		return TrashRestoreResult{}, err
	}
	bindingsRestored, bindingWarnings := m.restoreSiteDatabases(ctx, snap.ID, entry.BindingsJSON)
	restored, err := trash.RestoreTrash(ctx, entry.ID)
	if err != nil {
		// The site is back and the version is committed. The entry is left
		// for the reconciler, which will discard it when it sees the file.
		m.log().Warn("site.trash.restore_mark", "id", entry.ID, "err", err)
		restored = entry
	}
	return TrashRestoreResult{
		Site: result.Site, Trash: restored.Meta(),
		BindingsRestored: bindingsRestored, BindingWarnings: bindingWarnings,
	}, nil
}

// trashRestorePlan checks the row, pending history and domain claims before a
// trash restore is allowed to write anything.
func (m *Module) trashRestorePlan(ctx context.Context, st Store, versions VersionStore, entry sitemodel.Trash, snap sitemodel.Site, actor, tool string) (changePlan, error) {
	if _, err := st.Get(ctx, snap.ID); err == nil {
		return changePlan{}, coded(CodeSiteExists, fmt.Sprintf("site %s already exists", snap.ID))
	} else if !isNotFound(err) {
		return changePlan{}, err
	}
	if err := m.refusePending(ctx, versions, snap.ID); err != nil {
		return changePlan{}, err
	}
	if err := m.claimCheck(ctx, st, snap); err != nil {
		return changePlan{}, err
	}
	return changePlan{
		site:            snap,
		conf:            entry.Conf,
		digest:          entry.SHA256,
		template:        snap.Template,
		templateVersion: snap.TemplateVersion,
		prev:            sitemodel.Site{},
		hadPrev:         false,
		actor:           actor,
		tool:            tool,
		note:            "restore from trash " + entry.ID,
	}, nil
}

// PurgeTrash removes one entry permanently: the agent's file first, the row
// second. A failed agent call leaves the row for a later retry.
func (m *Module) PurgeTrash(ctx context.Context, trashID string) error {
	trash, err := m.trashStore()
	if err != nil {
		return err
	}
	list, err := trash.ListTrash(ctx)
	if err != nil {
		return trashError(err)
	}
	siteID := ""
	for _, entry := range list {
		if entry.ID == trashID {
			siteID = entry.SiteID
			break
		}
	}
	if siteID == "" {
		return coded(CodeTrashNotFound, "trash entry not found")
	}

	lock := m.lockFor(siteID)
	if !lock.tryLock() {
		return coded(CodeSiteBusy, fmt.Sprintf("another change to site %s is in progress", siteID))
	}
	defer lock.unlock()

	if err := m.purgeTrashOnNode(ctx, siteID); err != nil {
		return err
	}
	if err := trash.DeleteTrash(ctx, trashID); err != nil {
		return fmt.Errorf("delete trash %s: %w", trashID, err)
	}
	return nil
}

// purgeTrashOnNode asks the agent to remove the newest trashed file for a
// site. The agent's existing contract is site-scoped; the row carries the
// trash id.
func (m *Module) purgeTrashOnNode(ctx context.Context, siteID string) error {
	c, err := m.caller()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(map[string]string{"id": siteID})
	if err != nil {
		return err
	}
	_, data, err := c.Call(ctx, "site.purgeTrash", raw)
	if err != nil {
		return linkError("site.purgeTrash", err)
	}
	var res struct {
		OK   bool   `json:"ok"`
		Code string `json:"code"`
		Msg  string `json:"msg"`
	}
	if len(data) > 0 && json.Unmarshal(data, &res) == nil && !res.OK && res.Code != "" {
		return coded(res.Code, res.Msg)
	}
	return nil
}

func trashError(err error) error {
	switch {
	case errors.Is(err, sitemodel.ErrTrashNotFound):
		return coded(CodeTrashNotFound, err.Error())
	case errors.Is(err, sitemodel.ErrTrashExpired):
		return coded(CodeTrashExpired, err.Error())
	default:
		return err
	}
}
