package site

// The two narrow stores added after S1: certificates and backups. Keeping them
// out of module.go is both a file-budget split and a reminder that neither is
// the site table itself.

import (
	"context"
	"time"

	"saopanel/internal/jobs"
	sitemodel "saopanel/internal/site"
)

// CertificateStore is the certificate metadata table. A certificate has its
// own lifecycle: absent, pending, valid, expired or failed.
type CertificateStore interface {
	SaveCertificate(ctx context.Context, c sitemodel.Certificate) error
	GetCertificate(ctx context.Context, siteID string) (sitemodel.Certificate, error)
	ListCertificates(ctx context.Context) ([]sitemodel.Certificate, error)
}

// BackupStore is the catalog of local site backups. The archive is an agent
// artifact; this interface only stores what the panel knows about it.
type BackupStore interface {
	InsertBackup(ctx context.Context, b sitemodel.Backup) error
	GetBackup(ctx context.Context, id string) (sitemodel.Backup, error)
	ListBackups(ctx context.Context, siteID string) ([]sitemodel.BackupMeta, error)
	SetBackupJob(ctx context.Context, id, jobID string) error
	MarkBackupReady(ctx context.Context, id string, size int64, sha, configSHA, filesSHA string, files int64, now time.Time) error
	SetBackupDBIncluded(ctx context.Context, id string, included bool) error
	MarkBackupFailed(ctx context.Context, id, msg string, now time.Time) error
	MarkBackupDeleted(ctx context.Context, id string, now time.Time) error
	ReadyBackups(ctx context.Context, siteID string) ([]sitemodel.BackupMeta, error)
}

// JobQueue is the part of the durable queue backup jobs use. Keeping it an
// interface lets the backup flow be exercised without a running agent.
type JobQueue interface {
	Submit(ctx context.Context, spec jobs.Spec) (jobs.Job, bool, error)
	Get(ctx context.Context, id string) (jobs.Job, error)
}
