package agentcore

// The startup half of the installed-app ledger repair. internal/appstore/
// reconcile owns the rules (what counts as installed, what an existing row
// means); this file only gives it the agent's manifest/app directories. Keeping
// it here means a test can construct an Agent with AppPaths and exercise the
// same wiring the production startup uses.

import (
	"context"
	"log/slog"

	"saopanel/internal/appstore/reconcile"
)

// ReconcileInstalledApps repairs sp_appstore_installed from the manifests and
// version directories this agent already uses. con is the ledger repository
// (*appstorerepo.Repo in production); units is the systemd query, faked in
// tests. The call is synchronous so it finishes before the API starts serving;
// the caller logs a failure and keeps running.
func (a *Agent) ReconcileInstalledApps(ctx context.Context, ledger reconcile.Ledger,
	units reconcile.UnitRunner, log *slog.Logger) (reconcile.Result, error) {
	return reconcile.Run(ctx, reconcile.Options{
		ManifestDir: a.appPaths.ManifestDir,
		AppsRoot:    a.appPaths.AppsRoot,
		Ledger:      ledger,
		Units:       units,
		Logger:      log,
	})
}
