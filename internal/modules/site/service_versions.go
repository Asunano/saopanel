package site

// Version history and the recycle bin, as resources of their own.
//
// A restore is not a database edit. It takes the bytes a version holds, asks
// the node to write them, and only then records a new current version. The
// old version stays in the history; a restore allocates a new number.
//
// The delete path keeps its own transaction in archive.go. This file only
// adds the two resources T4 exposes: reading the history, and reading or
// restoring what is in the trash.

import (
	"context"
	"errors"
	"fmt"

	"saopanel/internal/core/approval"
	sitemodel "saopanel/internal/site"
)

// Stable failure codes for the new resources. They are returned through the
// module's normal coded-error path, so the HTTP and tool layers do not grow
// special cases for them.
const (
	CodeVersionNotFound  = "version_not_found"
	CodeTrashNotFound    = "trash_not_found"
	CodeTrashExpired     = "trash_expired"
	CodeReconcileNeeded  = "reconcile_needed"
	CodeSiteExists       = "site_exists"
	CodeSiteNotFound     = "site_not_found"
	CodeConfirmRequired  = "confirm_required"
	CodeVersionIsCurrent = "version_is_current"
)

// VersionList is the version-history response. Current is 0 when a legacy
// site has no current row; the list itself is still readable.
type VersionList struct {
	Versions []sitemodel.VersionMeta `json:"versions"`
	Current  int                     `json:"current"`
}

// VersionDetail is one version, with the configuration bytes a restore
// would write.
type VersionDetail struct {
	sitemodel.VersionMeta
	Conf string `json:"conf"`
}

// RestoreResult is what a restore returns to the API.
type RestoreResult struct {
	Site     sitemodel.Site          `json:"site"`
	Versions []sitemodel.VersionMeta `json:"versions"`
}

// Versions returns the history, newest first, without configuration bodies.
func (m *Module) Versions(ctx context.Context, siteID string) (VersionList, error) {
	st, err := m.store()
	if err != nil {
		return VersionList{}, err
	}
	if _, err := st.Get(ctx, siteID); err != nil {
		return VersionList{}, versionError(err)
	}
	versions, err := m.versionStore()
	if err != nil {
		return VersionList{}, err
	}
	list, err := versions.ListVersions(ctx, siteID)
	if err != nil {
		return VersionList{}, versionError(err)
	}
	current, err := versions.CurrentVersion(ctx, siteID)
	if err != nil && !errors.Is(err, sitemodel.ErrNoCurrent) {
		return VersionList{}, versionError(err)
	}
	out := VersionList{Versions: list}
	if err == nil {
		out.Current = current.Version
	}
	return out, nil
}

// Version returns one version with its configuration.
func (m *Module) Version(ctx context.Context, siteID string, version int) (VersionDetail, error) {
	if version <= 0 {
		return VersionDetail{}, coded(CodeVersionNotFound, "version must be positive")
	}
	st, err := m.store()
	if err != nil {
		return VersionDetail{}, err
	}
	if _, err := st.Get(ctx, siteID); err != nil {
		return VersionDetail{}, versionError(err)
	}
	versions, err := m.versionStore()
	if err != nil {
		return VersionDetail{}, err
	}
	v, err := versions.GetVersion(ctx, siteID, version)
	if err != nil {
		return VersionDetail{}, versionError(err)
	}
	return VersionDetail{VersionMeta: v.Meta(), Conf: v.Conf}, nil
}

// RestoreVersion writes a version's exact bytes through the six steps and
// records the result under a new version number.
//
// It does not re-render: a restore that rendered today's template could not
// promise "the bytes that were there on Tuesday".
func (m *Module) RestoreVersion(ctx context.Context, siteID string, version int, actor, tool string) (RestoreResult, error) {
	if version <= 0 {
		return RestoreResult{}, coded(CodeVersionNotFound, "version must be positive")
	}
	lock := m.lockFor(siteID)
	if !lock.tryLock() {
		return RestoreResult{}, coded(CodeSiteBusy, fmt.Sprintf("another change to site %s is in progress", siteID))
	}
	defer lock.unlock()

	st, err := m.store()
	if err != nil {
		return RestoreResult{}, err
	}
	versions, err := m.versionStore()
	if err != nil {
		return RestoreResult{}, err
	}
	current, err := st.Get(ctx, siteID)
	if err != nil {
		return RestoreResult{}, versionError(err)
	}
	if err := m.refusePending(ctx, versions, siteID); err != nil {
		return RestoreResult{}, err
	}
	if current.Version == version {
		return RestoreResult{}, coded(CodeVersionIsCurrent,
			fmt.Sprintf("version %d is already current", version))
	}
	target, err := versions.GetVersion(ctx, siteID, version)
	if err != nil {
		return RestoreResult{}, versionError(err)
	}
	if err := m.claimCheck(ctx, st, current); err != nil {
		return RestoreResult{}, err
	}

	plan := changePlan{
		site:            current,
		conf:            target.Conf,
		digest:          target.SHA256,
		template:        target.Template,
		templateVersion: target.TemplateVersion,
		base:            current.Version,
		prev:            current,
		hadPrev:         true,
		actor:           actor,
		tool:            tool,
		note:            fmt.Sprintf("restore version %d", version),
	}
	return m.finishRestore(ctx, st, versions, plan)
}

// saveAs is the tool layer's save path. It keeps the actor and tool on the
// version taught by site.create/site.update, while service.go's Save keeps
// its original panel/site.save behaviour.
func (m *Module) saveAs(ctx context.Context, in sitemodel.Site, actor, tool string) (sitemodel.Site, []string, error) {
	res, err := m.Change(ctx, ChangeInput{
		Site:       in,
		Actor:      actor,
		Tool:       tool,
		ApprovalID: approval.IDFrom(ctx),
	})
	if err != nil {
		return sitemodel.Site{}, nil, err
	}
	// Save deliberately leaves sp_sites.version at the pre-commit value;
	// CommitVersion moves it. Re-read after the commit so a tool caller sees
	// the version that the version list reports as current.
	current, err := m.Get(ctx, in.ID)
	if err != nil {
		m.log().Warn("site.save.read_back", "id", in.ID, "err", err)
		current = res.Site
	}
	return current, res.Warnings, nil
}

// siteExists answers the explicit create/update check without changing the
// site's own read path.
func (m *Module) siteExists(ctx context.Context, id string) (bool, error) {
	st, err := m.store()
	if err != nil {
		return false, err
	}
	if _, err := st.Get(ctx, id); err == nil {
		return true, nil
	} else if isNotFound(err) {
		return false, nil
	} else {
		return false, err
	}
}

// finishRestore is the common second half of both restore paths: record the
// pending row, apply the exact bytes, then commit the new version.
func (m *Module) finishRestore(ctx context.Context, st Store, versions VersionStore, plan changePlan) (RestoreResult, error) {
	pending, err := versions.CreatePending(ctx, plan.versionRow())
	if err != nil {
		return RestoreResult{}, err
	}
	if _, err := m.applyChange(ctx, plan.site, plan.conf); err != nil {
		m.rollbackVersion(ctx, versions, plan.site.ID, pending.Version, err)
		return RestoreResult{}, err
	}
	saved, err := m.persistChange(ctx, st, versions, plan, pending.Version)
	if err != nil {
		return RestoreResult{}, err
	}
	// The real store deliberately does not move sp_sites.version in Save: the
	// commit does. Re-read after the commit so the response carries the version
	// that is actually current, not the row Save happened to return.
	current, err := m.Get(ctx, plan.site.ID)
	if err != nil {
		m.log().Warn("site.restore.read_back", "id", plan.site.ID, "err", err)
		current = saved
	}
	if err := versions.PruneVersions(ctx, plan.site.ID); err != nil {
		m.log().Error("site.restore.prune", "id", plan.site.ID, "err", err)
	}
	list, err := m.Versions(ctx, plan.site.ID)
	if err != nil {
		m.log().Warn("site.restore.versions", "id", plan.site.ID, "err", err)
		return RestoreResult{Site: current}, nil
	}
	return RestoreResult{Site: current, Versions: list.Versions}, nil
}

// refusePending keeps a restore from stacking another change on a site whose
// previous change still has no answer.
func (m *Module) refusePending(ctx context.Context, versions VersionStore, siteID string) error {
	list, err := versions.ListVersions(ctx, siteID)
	if err != nil {
		return versionError(err)
	}
	for _, v := range list {
		if v.Status == sitemodel.StatusPending {
			return coded(CodeReconcileNeeded,
				fmt.Sprintf("site %s has a pending version; reconcile it first", siteID))
		}
	}
	return nil
}

func coded(code, msg string) error {
	return &sitemodel.Error{CodeName: code, Msg: msg}
}

func versionError(err error) error {
	switch {
	case errors.Is(err, sitemodel.ErrVersionNotFound), errors.Is(err, sitemodel.ErrNotFound):
		return coded(CodeVersionNotFound, err.Error())
	default:
		return err
	}
}
