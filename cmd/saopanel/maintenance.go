package main

// Maintenance wiring: log rotation, the panel's own backup schedule and the
// audit reader. Kept out of serve.go so the lifecycle file stays readable and
// newApp stays inside its function budget.

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"saopanel/internal/loglife"
	logspkg "saopanel/internal/modules/logs"
	"saopanel/internal/paths"
	"saopanel/internal/selfbackup"
)

func (a *app) startMaintenance(ctx context.Context, b *boot, c *core) error {
	panelLog := paths.Log()
	siteLog := siteLogDir(b)
	roots := dedupeRoots(panelLog, siteLog)
	policy := b.cfg.LogLifecycleSettings(panelLog, siteLog)
	life, err := loglife.New(loglife.Options{
		Policy:       policy,
		AllowedRoots: roots,
		ConfigPath:   b.opts.configPath,
		Logger:       b.logger,
	})
	if err != nil {
		return fmt.Errorf("log lifecycle: %w", err)
	}
	backupPolicy := b.cfg.SelfBackupSettings(filepath.Join(paths.Backups(), "panel"))
	backups, err := selfbackup.New(selfbackup.Options{
		DB: c.db.SQL(), DBPath: paths.DB(), Dir: backupPolicy.Dir,
		AuthKeyPath: paths.AuthKey(), Version: Version, Commit: Commit,
		Enabled: backupPolicy.Enabled, Keep: backupPolicy.Keep, At: backupPolicy.At,
		Logger: b.logger,
	})
	if err != nil {
		return fmt.Errorf("panel self-backup: %w", err)
	}
	if mod, ok := a.reg.Get(logspkg.Name); ok {
		if lm, ok := mod.(*logspkg.Module); ok {
			lm.SetLifecycle(life)
			lm.SetBackups(backups)
			lm.SetAudit(c.audit)
		}
	}
	life.Start(ctx)
	backups.Start(ctx)
	return nil
}

func dedupeRoots(dirs ...string) []string {
	seen := make(map[string]bool, len(dirs))
	out := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		dir = filepath.Clean(strings.TrimSpace(dir))
		if dir == "." || dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		out = append(out, dir)
	}
	return out
}
