package site

// The module's one rendering entry point. It exists so the deployment's
// ports, challenge root and certificate root are applied in one place
// instead of being repeated at each call site.

import (
	"path/filepath"

	"saopanel/internal/site"
)

func (m *Module) templateData(v site.Site) site.TemplateData {
	d := site.TemplateDataForDeployment(v, m.deps.LogDir,
		m.deps.HTTPPort, m.deps.TLSPort, m.deps.AcmeRoot, m.deps.CertDir)
	if v.Template == site.TemplatePHPWebApp {
		d.AuthFile = filepath.Join(m.deps.WebAppRoot, v.ID, "htpasswd")
	}
	return d
}

// renderSite renders the site with the template its row names.
func (m *Module) renderSite(v site.Site) (string, error) {
	tpl, _, err := m.templateFor(v)
	if err != nil {
		return "", err
	}
	conf, _, err := site.RenderTemplate(tpl, m.templateData(v))
	if err != nil {
		return "", err
	}
	return conf, nil
}
