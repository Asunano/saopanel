// Package modules hosts the 16 panel modules:
//
//	dashboard, system, monitor, terminal, settings, file, logs, ai,
//	appstore, cron, site, docker, database, redis, takeover, security
//
// M0-1 creates the package only. Each module becomes an empty shell in M0-2
// (Name/Meta/Depends/Register/Start/Stop), wired through registry.go — the one
// shared file a new module touches. Modules never import each other; shared
// capability sinks into internal/core, enforced by `make lint-arch` (M0-2).
package modules
