package main

// The storage + safety half of the panel, built before the modules so a module
// can never hold a nil pipeline. Split from serve.go to keep both files inside
// the architecture budget.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/safety/pipeline"
	"saopanel/internal/core/safety/snapshot"
	"saopanel/internal/core/sshtargets"
	"saopanel/internal/core/store"
	"saopanel/internal/paths"
	"saopanel/internal/store/writer"
)

type core struct {
	db    *store.DB
	ssh   *sshtargets.Service
	w     *writer.Writer
	pol   *policy.Policy
	snaps *snapshot.Store
	appr  *approval.Service
	pipe  *pipeline.Pipeline
	audit *audit.SQLSink
}

func (c *core) close() {
	if c.ssh != nil {
		c.ssh.CloseAll("panel_shutdown")
	}
	if c.audit != nil {
		c.audit.Close()
	}
	if c.w != nil {
		c.w.Close()
	}
	if c.db != nil {
		c.db.Close()
	}
}

func openCore(ctx context.Context, b *boot) (*core, error) {
	if err := os.MkdirAll(paths.State(), 0o700); err != nil {
		return nil, fmt.Errorf("create state dir %s: %w", paths.State(), err)
	}
	db, err := store.Open(ctx, paths.DB())
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	c := &core{db: db, ssh: sshtargets.New(sshtargets.Options{
		DB: db.SQL(), KeyPath: paths.SSHKey(), Logger: b.logger,
	})}
	w, err := writer.Open(db.SQL(), writer.Options{Logger: b.logger})
	if err != nil {
		c.close()
		return nil, err
	}
	c.w = w
	w.Start(ctx)

	// The audit trail is a core service, not a module: it must be recording
	// before the first module starts. The journal line stays as the second
	// sink so journalctl-based diagnostics keep working.
	auditCfg := b.cfg.SelfBackupSettings(filepath.Join(paths.Backups(), "panel"))
	sink, err := audit.NewSQLSink(audit.SQLOptions{
		DB:            db.SQL(),
		Logger:        b.logger,
		ArchiveDir:    filepath.Join(paths.Log(), "audit"),
		RetentionDays: auditCfg.AuditRetentionDays,
		PanelID:       b.cfg.Panel.ID,
	})
	if err != nil {
		c.close()
		return nil, err
	}
	audit.SetSink(audit.MultiSink{Sinks: []audit.Sink{audit.NewLogSink(b.logger), sink}})
	sink.Start(ctx)
	c.audit = sink

	c.pol = policy.New(policy.Options{DataDir: b.dataDir})
	c.snaps = snapshot.New(paths.Snapshots(), snapshot.Options{})
	appr, err := approval.New(approval.Options{DB: db.SQL(), Writer: w, Logger: b.logger})
	if err != nil {
		c.close()
		return nil, err
	}
	c.appr = appr
	pipe, err := pipeline.New(pipeline.Options{Policy: c.pol, Snapshots: c.snaps, Logger: b.logger})
	if err != nil {
		c.close()
		return nil, err
	}
	c.pipe = pipe
	return c, nil
}
