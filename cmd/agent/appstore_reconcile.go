package main

// Startup repair of the installed-app ledger, with the production unit runner.
// The rules live in internal/appstore/reconcile; this file supplies the host's
// systemctl answer and the agent's database handle, and makes the failure mode
// visible without turning it into a startup failure.

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"saopanel/internal/agentcore"
	"saopanel/internal/core/appstorerepo"
	"saopanel/internal/core/store"
	"saopanel/internal/jobs/appinstall"
)

// systemdUnits answers "is this unit active?" through the same Env the installer
// uses. is-active exits non-zero for an inactive unit while still printing
// "inactive", so a non-empty answer is authoritative and the exit status is not.
type systemdUnits struct{ env appinstall.Env }

func (u systemdUnits) UnitActive(ctx context.Context, unit string) (bool, error) {
	out, err := u.env.Systemctl(ctx, "is-active", unit)
	state := strings.TrimSpace(out)
	if state == "active" {
		return true, nil
	}
	if err != nil && state == "" {
		return false, fmt.Errorf("is-active %s: %w", unit, err)
	}
	return false, nil
}

// reconcileInstalledApps records the apps whose directories survived but whose
// ledger row did not. It runs after the node database and the agent are ready
// and before the HTTP surface serves, so the panel's first GET /v1/apps sees
// the repaired rows. A failure is logged and the agent continues: a missing row
// is a wrong picture, not a reason to stop the node.
func reconcileInstalledApps(ctx context.Context, agent *agentcore.Agent,
	db *store.DB, logger *slog.Logger) {
	if agent == nil || db == nil || db.SQL() == nil {
		logger.Warn("appstore ledger reconciliation skipped: node database unavailable")
		return
	}
	repo := appstorerepo.New(db.SQL(), agent.NodeID(), time.Now)
	res, err := agent.ReconcileInstalledApps(ctx, repo, systemdUnits{appinstall.NewHost()}, logger)
	fields := []any{
		"scanned", res.Scanned, "added", res.Added, "healed", res.Healed,
		"untouched", res.Untouched, "no_current", res.NoCurrent, "failed", res.Failed,
	}
	if err != nil {
		logger.Warn("appstore ledger reconciliation incomplete", append(fields, "err", err)...)
		return
	}
	if res.Added > 0 || res.Healed > 0 {
		logger.Info("appstore ledger reconciled", fields...)
	}
}
