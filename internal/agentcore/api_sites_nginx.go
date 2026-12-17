package agentcore

import (
	"saopanel/internal/paths"
	"saopanel/pkg/agentapi"
)

// siteNginxState reports whether a web server (store nginx/OpenResty or PATH)
// resolves. The site page's KPI must not claim ready on a node that has no
// binary, and an OpenResty-only node must not look broken.
func (s *APIServer) siteNginxStatePtr() *agentapi.SiteNginxState {
	if s.agent == nil || s.agent.site == nil {
		return &agentapi.SiteNginxState{Code: "nginx_missing", Msg: "the agent site manager is not configured"}
	}
	bin, code, msg := s.agent.site.NginxStatus()
	return &agentapi.SiteNginxState{OK: code == "", Code: code, Msg: msg, Bin: bin}
}

// siteLayout is the node's site layout as SiteList reports it: where a site
// root is created and where the rendered site files live. The agent's
// SiteManager is the source (its constructor filled the defaults), with
// paths.WWW/paths.SiteConf as the fallback for a server built without one —
// NewSiteManager applies the same defaults, so the two cannot drift.
func (s *APIServer) siteLayout() (webRoot, confDir string) {
	webRoot, confDir = paths.WWW(), paths.SiteConf()
	if site := s.agent.site; site != nil {
		if site.opts.WebRoot != "" {
			webRoot = site.opts.WebRoot
		}
		if site.opts.ConfDir != "" {
			confDir = site.opts.ConfDir
		}
	}
	return webRoot, confDir
}
