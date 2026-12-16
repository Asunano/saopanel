-- 0044_drop_legacy_panel_domain: remove the panel-owned domain tables that
-- P7-2..P7-4 retired (docs/plan/19-P7-legacy壳移除.md §P7-5).
--
-- Development baseline only. The user decision for P7-5 is explicit: no data
-- compatibility, no export and no long-lived `legacy drop` command. This file
-- is a one-shot migration in the dev baseline; a production tag must not carry
-- it, because it destroys every site, database, app-store, cron and job row the
-- panel used to own. There is no rollback for the data, only a code rollback
-- point.
--
-- What is dropped and why (all were panel-side copies; the agent owns the live
-- rows in its own state/node.db under the same names):
--   site:       sp_site_databases -> sp_site_backups / sp_site_certificates /
--               sp_site_versions / sp_site_trash -> sp_sites
--   database:   sp_database_server_backups -> sp_databases -> sp_database_servers
--               and the older read-only sp_database_sources
--   appstore:   sp_appstore_installed
--   cron:       sp_cron_tasks
--   panel jobs: job_logs / job_attempts -> jobs
--
-- The order is the foreign-key order. sp_site_databases references sp_sites and
-- sp_databases; sp_databases, sp_database_server_backups reference
-- sp_database_servers. SQLite refuses to drop a parent while a child exists, so
-- children go first. The other tables declare no foreign keys; their grouping
-- only keeps the file readable.
--
-- Deliberately not dropped: nodes, node_enrollments, node_credentials,
-- panel_client_keys, panel_settings, node_writer_leases, node_api_addrs,
-- auth/audit/AI/monitor tables (users, auth_*, audit_logs, ai_*, sp_ai_*,
-- sp_metrics_*, sp_alert_*, sp_notification_*, sp_api_keys). Those are the
-- panel's own domain or P1/P8 node coordination, not the retired legacy shell.
--
-- IF EXISTS makes a manual re-run harmless (the runner records the version, so
-- a normal restart never executes it twice). It also lets a database that never
-- had one of these tables (or a test fixture that stops before 0044) apply the
-- migration without inventing a table first.

DROP TABLE IF EXISTS sp_site_databases;
DROP TABLE IF EXISTS sp_site_backups;
DROP TABLE IF EXISTS sp_site_certificates;
DROP TABLE IF EXISTS sp_site_versions;
DROP TABLE IF EXISTS sp_site_trash;
DROP TABLE IF EXISTS sp_sites;

DROP TABLE IF EXISTS sp_database_server_backups;
DROP TABLE IF EXISTS sp_databases;
DROP TABLE IF EXISTS sp_database_servers;
DROP TABLE IF EXISTS sp_database_sources;

DROP TABLE IF EXISTS sp_appstore_installed;
DROP TABLE IF EXISTS sp_cron_tasks;

DROP TABLE IF EXISTS job_logs;
DROP TABLE IF EXISTS job_attempts;
DROP TABLE IF EXISTS jobs;
