// Package modules hosts the 7 panel modules:
//
//	dashboard, monitor, terminal, settings, ai,
//	docker, security
//
// The system and redis domain modules were deleted in P7-3, then file, cron
// and logs, and finally site, appstore and database. Their pages stay in
// internal/panelnav and call the BFF/agent v1 API; only the panel-side module
// code is gone.
//
// M0-1 creates the package only. Each module becomes an empty shell in M0-2
// (Name/Meta/Depends/Register/Start/Stop), wired through registry.go — the one
// shared file a new module touches. Modules never import each other; shared
// capability sinks into internal/core, enforced by `make lint-arch` (M0-2).
package modules
