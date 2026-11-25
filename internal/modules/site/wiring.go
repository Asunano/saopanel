package site

// Second-half wiring and the one path constant the site module exports.

import (
	"saopanel/internal/core/registry"
	"saopanel/internal/jobs"
)

func (*Module) Register(*registry.Registry) error { return nil }

// SetJobs attaches the durable queue. A backup without a queue is refused.
func (m *Module) SetJobs(svc *jobs.Service) {
	m.jobs = svc
}

func withWebAppRoot(d Deps) Deps {
	if d.WebAppRoot == "" {
		d.WebAppRoot = "/var/lib/saopanel/webapps"
	}
	return d
}

// DefaultConfDir matches the agent's default. The two are configured separately
// (panel.yaml vs agent.yaml) so a non-default install can point both at the same
// directory without this package guessing.
const DefaultConfDir = "/var/lib/saopanel/site-conf"
