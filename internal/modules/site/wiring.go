package site

// Second-half wiring.

import "saopanel/internal/jobs"

// SetJobs attaches the durable queue. A backup without a queue is refused.
func (m *Module) SetJobs(svc *jobs.Service) {
	m.jobs = svc
}
