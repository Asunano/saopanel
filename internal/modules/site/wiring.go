package site

// Second-half wiring.

import "saopanel/internal/jobs"

// SetJobs attaches the durable queue. A backup without a queue is refused.
func (m *Module) SetJobs(svc *jobs.Service) {
	m.jobs = svc
}

// SetDatabaseBackups receives the database module through the composition
// root. The modules do not import each other; the interface is the seam.
func (m *Module) SetDatabaseBackups(s DatabaseBackupService) {
	m.deps.Databases = s
}
