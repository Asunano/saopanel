package site

// Steps 0 and 1 of a change: what the operator asked for, checked and
// rendered.
//
// They are apart from the rest of the change because they are the only steps
// that happen entirely inside the panel. Nothing has touched the host yet,
// and nothing will if either of them refuses - which is why they are worth
// doing first.

import (
	"context"

	sitemodel "saopanel/internal/site"
)

// changePlan is a change that has been checked and rendered, and is ready to
// be recorded.
//
// It carries what the later steps need and nothing else: the site as it
// should look like, the bytes to write, the version they came from, and the
// row that was there before.
type changePlan struct {
	// site is the normalized site: the request, checked.
	site sitemodel.Site
	// conf is the configuration to write.
	conf string
	// digest is the sha256 of conf.
	digest string
	// template and templateVersion record which template wrote it, so the
	// version history says how the bytes came to be.
	template        string
	templateVersion int
	// base is the version the site is on now, or 0 for a new site.
	base int
	// prev is the row that was there before, if there was one.
	prev sitemodel.Site
	// hadPrev says whether there was a row.
	hadPrev bool
	// actor, tool, approvalID and note are who asked for the change and
	// what they said about it. The version history keeps them, so the
	// history says how a site came to look the way it does.
	actor      string
	tool       string
	approvalID string
	note       string
}

// versionRow is the pending version row for this plan.
func (p changePlan) versionRow() sitemodel.Version {
	return sitemodel.Version{
		SiteID:          p.site.ID,
		Status:          sitemodel.StatusPending,
		Template:        p.template,
		TemplateVersion: p.templateVersion,
		Conf:            p.conf,
		SHA256:          p.digest,
		BaseVersion:     p.base,
		Actor:           p.actor,
		Tool:            p.tool,
		ApprovalID:      p.approvalID,
		Note:            p.note,
	}
}

// planChange does steps 0 and 1: it checks the request and renders it.
//
// Step 0 refuses a domain another site already claims, because nginx would
// accept it with a warning and serve whichever file loaded first. Step 1
// renders the bytes and computes their digest, so the pending row can say
// what was meant to happen before anything is written down.
func (m *Module) planChange(ctx context.Context, st Store, in ChangeInput) (changePlan, error) {
	// A request that does not name a template version keeps the version the
	// site already uses. Without this, a name-only edit of a v1 site would
	// silently render v2 and add a configuration change nobody asked for.
	prev, hadPrev, err := m.previousRow(ctx, st, in.Site.ID)
	if err != nil {
		return changePlan{}, err
	}
	if hadPrev && in.Site.TemplateVersion == 0 {
		in.Site.Template = prev.Template
		in.Site.TemplateVersion = prev.TemplateVersion
	}
	v, err := sitemodel.Normalize(in.Site, m.deps.WebRoot)
	if err != nil {
		return changePlan{}, err
	}
	if err := m.claimCheck(ctx, st, v); err != nil {
		return changePlan{}, err
	}
	tpl, tplVersion, err := m.templateFor(v)
	if err != nil {
		return changePlan{}, err
	}
	conf, digest, err := sitemodel.RenderTemplate(tpl, m.templateData(v))
	if err != nil {
		return changePlan{}, err
	}
	// The base is the version the site is on now. It is what a rollback puts
	// back, so it is read before the pending row is written.
	//
	// It comes from the row, not from the request: the request says what the
	// site should look like afterwards, and the row says what it looks like
	// now. A caller that left the version out is not asking to reset the
	// site's history.
	base := 0
	if hadPrev {
		base = prev.Version
	}
	return changePlan{
		site:            v,
		conf:            conf,
		digest:          digest,
		template:        tpl.ID,
		templateVersion: tplVersion,
		base:            base,
		prev:            prev,
		hadPrev:         hadPrev,
		actor:           in.Actor,
		tool:            in.Tool,
		approvalID:      in.ApprovalID,
		note:            in.Note,
	}, nil
}
