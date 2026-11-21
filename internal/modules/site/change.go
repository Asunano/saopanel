package site

// The six steps of a change, and the lock that keeps two of them from
// overlapping.
//
// A change is a transaction that spans two machines: the panel decides what
// the configuration should be, and the agent writes it and proves nginx will
// accept it. The steps are numbered because the order is the whole design:
//
//	0 precheck   the panel refuses before it touches the host
//	1 render     the panel writes the file's bytes and their digest
//	2 pending    the panel records the change before the agent is asked
//	3-5 agent    the agent writes the file, tests it, reloads
//	6 commit     the panel records that the change took effect
//
// The interesting property is what happens when the process dies in the
// middle. Steps 2 and 6 are the panel's, and they are separated by the
// agent's call, so a crash leaves a pending row: a question the panel asks
// itself the next time it starts. The reconciler answers it by looking at
// the file on the node, not by guessing.
//
// The lock is per site and covers all six steps, including the agent call.
// A second change to the same site is refused rather than queued: an
// operator who clicks save twice should hear that the site is busy, not
// wait for the first change to finish and then have both applied.

import (
	"context"
	"fmt"
	"strings"

	sitemodel "saopanel/internal/site"
)

// CodeSiteBusy is returned when another change to the same site is in flight.
const CodeSiteBusy = "site_busy"

// ChangeInput is one request to change a site.
type ChangeInput struct {
	// Site is what the site should look like afterwards.
	Site sitemodel.Site
	// Actor is who asked for it: "panel" for a person, or the tool's name
	// for the AI.
	Actor string
	// Tool is what asked for it. It is recorded on the version so the
	// history says how the change was made.
	Tool string
	// ApprovalID ties the change to an approval, when it needed one.
	ApprovalID string
	// Note is a free-text line the operator left with the change.
	Note string
}

// ChangeResult is what a change produced.
type ChangeResult struct {
	// Site is the row as it is now.
	Site sitemodel.Site
	// Warnings are the things the change could not fix. A server_name that
	// another file already claims is one: nginx accepts it with a warning and
	// serves whichever file loaded first.
	Warnings []string
	// Version is the number the change was recorded under.
	Version int
	// SHA256 is the digest of the file that is on the node now.
	SHA256 string
}

// siteLock is one site's lock.
//
// It is a channel rather than a mutex because the lock is tried, not waited
// for: a second change to a busy site has to be told so at once, and finding
// out whether a mutex is held means taking it.
type siteLock chan struct{}

// tryLock takes the lock if it is free. The bool says whether it took it.
//
// The channel holds one token, so a send succeeds only when the channel is
// empty. That makes the free case a send that would not block, which is
// what a select with a default is for.
func (l siteLock) tryLock() bool {
	select {
	case l <- struct{}{}:
		return true
	default:
		return false
	}
}

// unlock releases the lock.
func (l siteLock) unlock() {
	select {
	case <-l:
	default:
	}
}

// lockFor returns the lock for a site, creating it the first time.
//
// sync.Map is used rather than a mutex-guarded map because the lock itself is
// the thing being guarded, and a mutex around it would be a second lock to
// think about. LoadOrStore makes the creation atomic.
func (m *Module) lockFor(siteID string) siteLock {
	v, _ := m.siteLocks.LoadOrStore(siteID, siteLock(make(chan struct{}, 1)))
	return v.(siteLock)
}

// Change makes a site look different, in six steps.
//
// The failure behaviour is the point. A failure before the agent was asked
// touches nothing. A failure at the agent leaves the old file serving and
// the version rolled back. A failure at the commit leaves the new file
// serving and the version pending, which is what the reconciler finds the
// next time the panel starts.
func (m *Module) Change(ctx context.Context, in ChangeInput) (ChangeResult, error) {
	siteID := in.Site.ID
	if siteID == "" {
		return ChangeResult{}, &sitemodel.Error{CodeName: "id_required", Msg: "the site id is required"}
	}
	lock := m.lockFor(siteID)
	if !lock.tryLock() {
		// Refused, not queued. The operator is told the site is busy and can
		// try again; a queue would hold the request open and answer with
		// whatever the first change did.
		return ChangeResult{}, &sitemodel.Error{
			CodeName: CodeSiteBusy,
			Msg:      fmt.Sprintf("another change to site %s is in progress", siteID)}
	}
	defer lock.unlock()

	return m.changeLocked(ctx, in)
}

// changeLocked is Change with the lock already held.
//
// It is separate so that the steps can be tested one at a time without
// standing a lock up around each of them.
func (m *Module) changeLocked(ctx context.Context, in ChangeInput) (ChangeResult, error) {
	st, err := m.store()
	if err != nil {
		return ChangeResult{}, err
	}
	versions, err := m.versionStore()
	if err != nil {
		return ChangeResult{}, err
	}

	// Steps 0 and 1: the change is checked and rendered. Nothing has touched
	// the host yet, and nothing will if either of them refuses.
	plan, err := m.planChange(ctx, st, in)
	if err != nil {
		return ChangeResult{}, err
	}

	// Step 2: pending. The change is recorded before the agent is asked, so a
	// crash from here on leaves a question the reconciler can answer.
	pending, err := versions.CreatePending(ctx, plan.versionRow())
	if err != nil {
		return ChangeResult{}, err
	}

	// Steps 3 to 5 happen on the node: the file is written, tested and
	// reloaded there, and the old file is put back if nginx refuses.
	applied, err := m.applyChange(ctx, plan.site, plan.conf)
	if err != nil {
		m.rollbackVersion(ctx, versions, plan.site.ID, pending.Version, err)
		return ChangeResult{}, err
	}

	// The row is written before the version is committed.
	//
	// The order is S1's "apply first, persist second": the file is on the
	// host before the row exists, so a row that cannot be written can be
	// undone by putting the old file back. Committing first would leave a
	// version that says the change is current while the row still describes
	// the old site - and the reconciler cannot repair that, because it only
	// knows about versions.
	saved, err := m.persistChange(ctx, st, versions, plan, pending.Version)
	if err != nil {
		return ChangeResult{}, err
	}

	if err := versions.PruneVersions(ctx, plan.site.ID); err != nil {
		m.log().Error("site.change.prune", "id", plan.site.ID, "err", err)
	}

	warnings := m.conflicts(ctx, plan.site)
	m.log().Info("site.change", "id", plan.site.ID, "version", pending.Version,
		"domains", strings.Join(plan.site.Domains, ","), "sha256", applied.SHA256)
	return ChangeResult{
		Site:     saved,
		Warnings: warnings,
		Version:  pending.Version,
		SHA256:   applied.SHA256,
	}, nil
}

// persistChange writes the row and commits the version.
//
// It is the last two steps of a change, and they are together because the
// order between them is the point.
//
// The row comes first. The file is already on the host, so a row that cannot
// be written is undone by putting the old file back - which is S1's "apply
// first, persist second". Committing first would leave a version that says
// the change is current while the row still describes the old site, and the
// reconciler cannot repair that, because it only knows about versions.
//
// The commit comes second, and a commit that fails is not undone: the file
// is on the host and the version stays pending, which is the one state the
// reconciler can settle on its own.
func (m *Module) persistChange(ctx context.Context, st Store, versions VersionStore, plan changePlan, version int) (sitemodel.Site, error) {
	plan.site.Version = version
	saved, err := st.Save(ctx, plan.site)
	if err != nil {
		// The row is gone, so the file has to go back too. The base
		// version's configuration is put back - the exact bytes that were
		// there, not a fresh rendering of what the row used to say.
		m.revertFile(ctx, plan.site.ID, plan.base, plan.prev, plan.hadPrev)
		m.rollbackVersion(ctx, versions, plan.site.ID, version, err)
		return sitemodel.Site{}, fmt.Errorf("the configuration was applied but not recorded: %w", err)
	}
	if _, err := versions.CommitVersion(ctx, plan.site.ID, version); err != nil {
		// The file is on the node and the database does not know. The version
		// stays pending, and the reconciler finds it next time the panel
		// starts: the file's digest is the target's, so the change did happen
		// and the commit is simply repeated.
		m.log().Error("site.change.commit", "id", plan.site.ID, "version", version, "err", err)
		return sitemodel.Site{}, fmt.Errorf("the configuration was applied but not recorded: %w", err)
	}
	return saved, nil
}

// templateFor picks the template a site is rendered from.
//
// The site's own template wins, because a site that was changed to another
// template keeps it. A site that never had one uses the template its runtime
// names, and a site with neither is static.
func (m *Module) templateFor(v sitemodel.Site) (sitemodel.Template, int, error) {
	id := v.Template
	if id == "" {
		id = string(v.Runtime)
	}
	if id == "" {
		id = sitemodel.TemplateStatic
	}
	version := v.TemplateVersion
	if version == 0 {
		cur, err := sitemodel.CurrentVersion(id)
		if err != nil {
			return sitemodel.Template{}, 0, err
		}
		version = cur
	}
	tpl, err := sitemodel.Lookup(id, version)
	if err != nil {
		return sitemodel.Template{}, 0, err
	}
	return tpl, version, nil
}

// previousRow reads the row a change is about to replace.
//
// A site that is not there yet is not an error: it is a create, and it has
// no base to roll back to.
func (m *Module) previousRow(ctx context.Context, st Store, id string) (sitemodel.Site, bool, error) {
	old, err := st.Get(ctx, id)
	switch {
	case err == nil:
		return old, true, nil
	case isNotFound(err):
		return sitemodel.Site{}, false, nil
	default:
		return sitemodel.Site{}, false, err
	}
}

// rollbackVersion records that a change did not take effect.
func (m *Module) rollbackVersion(ctx context.Context, versions VersionStore, siteID string, version int, cause error) {
	if err := versions.RollbackVersion(ctx, siteID, version); err != nil {
		m.log().Error("site.change.rollback", "id", siteID, "version", version, "err", err)
		return
	}
	m.log().Warn("site.change.failed", "id", siteID, "version", version, "err", cause)
}

// revertFile puts the configuration that was there before back on the node.
//
// The bytes come from the base version when the version history has them:
// the exact bytes that were on the host, not a rendering of what the row
// says. A site that predates the version table has no such bytes, so the
// previous row is rendered instead - the same fallback S1 had, and the best
// answer available.
//
// A site with no previous row had no file, so the file is removed instead.
func (m *Module) revertFile(ctx context.Context, siteID string, baseVersion int, prev sitemodel.Site, hadPrev bool) {
	if !hadPrev {
		// The site is being created, so the file has to go away again.
		if err := m.deleteOnNode(ctx, siteID); err != nil {
			m.log().Error("site.change.revert.delete", "id", siteID, "err", err)
		}
		return
	}
	if conf := m.baseConf(ctx, siteID, baseVersion); conf != "" {
		if err := m.applyConf(ctx, siteID, conf); err != nil {
			m.log().Error("site.change.revert.apply", "id", siteID, "err", err)
		}
		return
	}
	// The version history does not have the old bytes. The row does, and
	// rendering it is what S1 did.
	conf, err := sitemodel.Render(prev, m.deps.LogDir)
	if err != nil {
		m.log().Error("site.change.revert.render", "id", siteID, "err", err)
		return
	}
	if err := m.applyConf(ctx, siteID, conf); err != nil {
		m.log().Error("site.change.revert.apply", "id", siteID, "err", err)
	}
}

// baseConf reads the configuration of the version the site was on.
//
// It is empty when the version history does not have it, which is the case
// for a site that predates the table.
func (m *Module) baseConf(ctx context.Context, siteID string, baseVersion int) string {
	if baseVersion <= 0 {
		return ""
	}
	versions, err := m.versionStore()
	if err != nil {
		return ""
	}
	base, err := versions.GetVersion(ctx, siteID, baseVersion)
	if err != nil {
		m.log().Warn("site.change.revert.no_base_version", "id", siteID, "version", baseVersion)
		return ""
	}
	return base.Conf
}

// versionStore returns the version history, or a coded error when there is
// none.
func (m *Module) versionStore() (VersionStore, error) {
	if m.deps.Versions == nil {
		return nil, &sitemodel.Error{CodeName: CodeNoStore,
			Msg: "this panel has no version history"}
	}
	return m.deps.Versions, nil
}
