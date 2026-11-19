-- 0006_appstore: what the panel installed, and where it got to.
--
-- One row per app id: an app has one current version, the way a service has one
-- binary. The state machine is deliberately small (06 §5.2):
--
--   not_installed → installing → running ⇄ stopped → removing → not_installed
--
-- A row is created on install and deleted on uninstall, so "no row" and
-- not_installed mean the same thing; the explicit state exists so a crash
-- mid-install is visible as installing rather than as absent.

CREATE TABLE IF NOT EXISTS sp_appstore_installed (
    id          TEXT    PRIMARY KEY,
    version     TEXT    NOT NULL,
    build       TEXT    NOT NULL,
    version_dir TEXT    NOT NULL,
    state       TEXT    NOT NULL,
    unit        TEXT    NOT NULL DEFAULT '',
    caps_json   TEXT    NOT NULL DEFAULT '[]',
    message     TEXT    NOT NULL DEFAULT '',
    updated_at  INTEGER NOT NULL
);
