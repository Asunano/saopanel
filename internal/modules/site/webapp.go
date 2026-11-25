package site

// Web App sites: a PHP application installed by the app store, made reachable
// through the same six-step change every other site uses. The store owns the
// payload and credentials; this file owns the site row, the nginx file and the
// certificate.

import (
	"context"
	"fmt"
	"strings"

	sitemodel "saopanel/internal/site"
	"saopanel/internal/webapp"
)

const (
	CodeWebAppUnavailable = "webapp_unavailable"
	CodeWebAppExists      = "webapp_exists"
)

// EnsureWebApp creates a PHP site with basic auth and a certificate.
//
// Order matters: the payload is staged first, then the HTTP site is created
// (which needs the auth file), then the certificate is issued and the site is
// switched to TLS + redirect. A failure at any step removes the site row, the
// nginx file and the staged root, so no half-installed Web App is registered.
func (m *Module) EnsureWebApp(ctx context.Context, spec webapp.Spec) (webapp.Result, error) {
	if m.deps.Store == nil || m.deps.Versions == nil {
		return webapp.Result{}, coded(CodeWebAppUnavailable, "this panel has no site store")
	}
	if strings.TrimSpace(spec.PayloadDir) == "" || strings.TrimSpace(spec.AuthFile) == "" {
		return webapp.Result{}, coded("args_invalid", "a Web App needs a payload and an auth file")
	}
	if exists, err := m.siteExists(ctx, spec.ID); err != nil {
		return webapp.Result{}, err
	} else if exists {
		return webapp.Result{}, coded(CodeWebAppExists, "site "+spec.ID+" already exists")
	}
	v := sitemodel.Site{
		ID: spec.ID, Name: spec.Name, Domains: spec.Domains, Root: spec.Root,
		Runtime: sitemodel.RuntimePHP, PHPVersion: spec.PHPVersion,
		Template: sitemodel.TemplatePHPWebApp, TemplateVersion: 2,
	}
	norm, err := sitemodel.Normalize(v, m.webRoot())
	if err != nil {
		return webapp.Result{}, err
	}
	if err := m.stageWebApp(ctx, norm.ID, spec.PayloadDir, norm.Root); err != nil {
		return webapp.Result{}, err
	}
	cleanup := func(cause error) (webapp.Result, error) {
		m.rollbackWebApp(ctx, norm.ID, norm.Root)
		return webapp.Result{}, cause
	}
	if _, _, err := m.Save(ctx, norm); err != nil {
		return cleanup(err)
	}
	if _, err := m.IssueCertificate(ctx, norm.ID, "appstore", "site.webapp.install"); err != nil {
		return cleanup(err)
	}
	if _, err := m.UpdateCertificateSettings(ctx, norm.ID, true, false,
		"appstore", "site.webapp.install"); err != nil {
		return cleanup(err)
	}
	url := "https://" + norm.Domains[0] + "/"
	if m.deps.TLSPort != 0 && m.deps.TLSPort != 443 {
		url = fmt.Sprintf("https://%s:%d/", norm.Domains[0], m.deps.TLSPort)
	}
	m.log().Info("site.webapp.installed", "id", norm.ID, "url", url)
	return webapp.Result{SiteID: norm.ID, URL: url}, nil
}

// RemoveWebApp deletes the site through the normal archive path. The web root
// and the site-conf snapshot are kept: the operator's files are not this
// operation's to delete.
func (m *Module) RemoveWebApp(ctx context.Context, siteID string) error {
	if _, err := m.Get(ctx, siteID); err != nil {
		if isNotFound(err) {
			return nil
		}
		return err
	}
	return m.Delete(ctx, siteID)
}

func (m *Module) stageWebApp(ctx context.Context, id, payload, root string) error {
	return m.callAgentJSON(ctx, "site.webappStage", map[string]any{
		"id": id, "payload_dir": payload, "target_root": root,
	}, nil)
}

func (m *Module) removeWebAppRoot(ctx context.Context, id, root string) {
	if err := m.callAgentJSON(ctx, "site.webappRemove", map[string]any{
		"id": id, "target_root": root,
	}, nil); err != nil {
		m.log().Warn("site.webapp.remove_root", "id", id, "root", root, "err", err)
	}
}

// rollbackWebApp removes what a failed install created. It deliberately does
// not create a trash entry: there was never a working site to take back.
func (m *Module) rollbackWebApp(ctx context.Context, id, root string) {
	if st, err := m.store(); err == nil {
		_ = st.Delete(ctx, id)
	}
	if err := m.deleteOnNode(ctx, id); err != nil {
		m.log().Warn("site.webapp.rollback.delete_conf", "id", id, "err", err)
	}
	m.removeWebAppRoot(ctx, id, root)
}
